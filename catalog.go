package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type catalogEntry struct {
	ID          string `json:"id"`
	ShortID     string `json:"shortId"`
	DisplayName string `json:"displayName"`
}

type catalogSnapshot struct {
	Entries             []catalogEntry  `json:"entries"`
	PricingByID         json.RawMessage `json:"pricingById"`
	InputModalitiesByID json.RawMessage `json:"inputModalitiesById"`
	RouterBaseModelByID json.RawMessage `json:"routerBaseModelById"`
	ContextLengthByID   json.RawMessage `json:"contextLengthById"`
	SupportsToolsByID   json.RawMessage `json:"supportsToolsById"`
}

type catalogFile struct {
	Snapshot *catalogSnapshot `json:"snapshot"`
}

type catalogPricing struct {
	Input       float64 `json:"input"`
	Output      float64 `json:"output"`
	CachedInput float64 `json:"cachedInput"`
}

type catalogResult struct {
	Models []modelInfo
	Note   string
}

func parsePairs[T any](raw json.RawMessage) map[string]T {
	out := map[string]T{}
	if len(raw) == 0 {
		return out
	}
	var rows [][]json.RawMessage
	if err := json.Unmarshal(raw, &rows); err != nil {
		return out
	}
	for _, row := range rows {
		if len(row) < 2 {
			continue
		}
		var key string
		if err := json.Unmarshal(row[0], &key); err != nil {
			continue
		}
		var value T
		if err := json.Unmarshal(row[1], &value); err != nil {
			continue
		}
		out[key] = value
	}
	return out
}

func shortIDFor(entry catalogEntry) string {
	if entry.ShortID != "" {
		return entry.ShortID
	}
	parts := strings.Split(entry.ID, "/")
	return parts[len(parts)-1]
}

type catalogMetaCost struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
}

type catalogMeta struct {
	ContextWindow int64            `json:"contextWindow"`
	MaxTokens     int64            `json:"maxTokens"`
	Input         []string         `json:"input"`
	Cost          *catalogMetaCost `json:"cost"`
}

const catalogMetaScript = `
import { pathToFileURL } from "node:url";
import path from "node:path";
const [nexusDir, home] = process.argv.slice(1);
const cacheMod = await import(pathToFileURL(path.join(nexusDir, "lib/fireworks/serverless-catalog-cache.mjs")).href);
const specsMod = await import(pathToFileURL(path.join(nexusDir, "lib/fireworks/model-specs.mjs")).href);
const cache = cacheMod.readCatalogCache(home);
if (!cache?.snapshot) process.exit(2);
cacheMod.setServerlessCatalogSnapshot(cache.snapshot);
const out = {};
for (const e of cache.snapshot.entries) {
  const limits = specsMod.lookupFireworksModelLimits(e.id);
  out[e.id] = {
    contextWindow: limits.contextWindow,
    maxTokens: limits.maxTokens,
    input: specsMod.fireworksInputModalities(limits),
    cost: specsMod.lookupFireworksModelCost(e.id),
  };
}
process.stdout.write(JSON.stringify(out));
`

func loadCatalogMetadata(nexusDir, home string) map[string]catalogMeta {
	meta := map[string]catalogMeta{}
	node := resolveNodeExecutable()
	if node == "" {
		return meta
	}
	cachePath := filepath.Join(nexusDir, "lib", "fireworks", "serverless-catalog-cache.mjs")
	if !fileExists(cachePath) {
		return meta
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "--input-type=module", "-e", catalogMetaScript, nexusDir, home)
	out, err := cmd.Output()
	if err != nil {
		return meta
	}
	if err := json.Unmarshal(out, &meta); err != nil {
		return map[string]catalogMeta{}
	}
	return meta
}

func loadCatalogModels(paths paths) catalogResult {
	file := filepath.Join(paths.home, ".nexus", "catalog-cache.json")
	raw, err := os.ReadFile(file)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return catalogResult{Note: "Nexus catalog cache missing; run `nexus model list` once to populate it"}
		}
		return catalogResult{Note: "Nexus catalog unavailable (" + err.Error() + ")"}
	}

	var parsed catalogFile
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return catalogResult{Note: "Nexus catalog unavailable (" + err.Error() + ")"}
	}
	snapshot := parsed.Snapshot
	if snapshot == nil {
		var legacy catalogSnapshot
		if json.Unmarshal(raw, &legacy) == nil && len(legacy.Entries) > 0 {
			snapshot = &legacy
		}
	}
	if snapshot == nil || len(snapshot.Entries) == 0 {
		return catalogResult{Note: "Nexus catalog cache has no models"}
	}

	pricing := parsePairs[catalogPricing](snapshot.PricingByID)
	modalities := parsePairs[[]string](snapshot.InputModalitiesByID)
	contexts := parsePairs[int64](snapshot.ContextLengthByID)
	routerBase := parsePairs[string](snapshot.RouterBaseModelByID)
	metadata := loadCatalogMetadata(paths.nexusDir, paths.home)

	seen := map[string]bool{"auto": true}
	models := make([]modelInfo, 0, len(snapshot.Entries))
	for _, entry := range snapshot.Entries {
		if entry.ID == "" {
			continue
		}
		shortID := shortIDFor(entry)
		if shortID == "" || seen[shortID] {
			continue
		}
		if shortID == "auto" || shortID == "auto-instant" || shortID == "firerouter" {
			continue
		}
		seen[shortID] = true

		base := routerBase[entry.ID]
		if base == "" {
			base = entry.ID
		}
		contextWindow := contexts[entry.ID]
		if contextWindow == 0 {
			contextWindow = contexts[base]
		}
		if contextWindow == 0 {
			contextWindow = 1_000_000
		}
		input := modalities[entry.ID]
		if len(input) == 0 {
			input = modalities[base]
		}
		if len(input) == 0 {
			input = []string{"text"}
		}
		name := entry.DisplayName
		if name == "" {
			name = shortID
		}
		var cost *costInfo
		price, ok := pricing[entry.ID]
		if !ok {
			price, ok = pricing[base]
		}
		if ok {
			cost = &costInfo{
				Input:      price.Input,
				Output:     price.Output,
				CacheRead:  price.CachedInput,
				CacheWrite: 0,
			}
		}
		maxTokens := int64(131072)
		if enriched, ok := metadata[entry.ID]; ok {
			if enriched.ContextWindow > 0 {
				contextWindow = enriched.ContextWindow
			}
			if enriched.MaxTokens > 0 {
				maxTokens = enriched.MaxTokens
			}
			if len(enriched.Input) > 0 {
				input = enriched.Input
			}
			if enriched.Cost != nil {
				cost = &costInfo{
					Input:      enriched.Cost.Input,
					Output:     enriched.Cost.Output,
					CacheRead:  enriched.Cost.CacheRead,
					CacheWrite: enriched.Cost.CacheWrite,
				}
			} else {
				cost = nil
			}
		}
		models = append(models, modelInfo{
			ID:            shortID,
			Name:          name,
			Reasoning:     true,
			Input:         input,
			ContextWindow: contextWindow,
			MaxTokens:     maxTokens,
			Cost:          cost,
		})
	}
	note := ""
	if len(models) == 0 {
		note = "Nexus catalog cache has no models"
	}
	return catalogResult{Models: models, Note: note}
}
