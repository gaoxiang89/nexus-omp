package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type testEnv struct {
	root       string
	home       string
	nexusDir   string
	ompDir     string
	modelsPath string
	configPath string
}

func fixtureCatalog() map[string]any {
	return map[string]any{
		"cachedAt": 1,
		"snapshot": map[string]any{
			"entries": []any{
				map[string]any{"id": "auto", "shortId": "auto", "displayName": "Nexus Auto", "kind": "serverless"},
				map[string]any{"id": "accounts/fireworks/models/glm-5p4", "shortId": "glm-5p4", "displayName": "GLM-5.4", "kind": "serverless"},
				map[string]any{"id": "accounts/fireworks/routers/glm-latest", "shortId": "glm-latest", "displayName": "GLM 5.3 (Latest)", "kind": "serverless"},
				map[string]any{"id": "accounts/fireworks/routers/firerouter", "shortId": "firerouter", "displayName": "FireRouter", "kind": "serverless"},
				map[string]any{"id": "auto-instant", "shortId": "auto-instant", "displayName": "Nexus Auto Instant", "kind": "serverless"},
			},
			"pricingById": []any{
				[]any{"accounts/fireworks/models/glm-5p4", map[string]any{"input": 1.4, "cachedInput": 0.26, "output": 4.4}},
				[]any{"accounts/fireworks/models/glm-5p3", map[string]any{"input": 1.4, "cachedInput": 0.26, "output": 4.4}},
			},
			"inputModalitiesById": []any{
				[]any{"accounts/fireworks/models/glm-5p4", []any{"text", "image"}},
				[]any{"accounts/fireworks/models/glm-5p3", []any{"text"}},
			},
			"routerBaseModelById": []any{
				[]any{"accounts/fireworks/routers/glm-latest", "accounts/fireworks/models/glm-5p3"},
			},
			"contextLengthById": []any{
				[]any{"accounts/fireworks/models/glm-5p4", 1048576},
				[]any{"accounts/fireworks/models/glm-5p3", 1048576},
			},
			"supportsToolsById": []any{},
		},
	}
}

func setupEnv(t *testing.T, withCatalog, withKey bool) *testEnv {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	nexusDir := filepath.Join(root, "nexus", "setup-cli")
	ompDir := filepath.Join(home, ".omp", "agent")
	mustMkdir(t, filepath.Join(nexusDir, "bin"))
	mustWrite(t, filepath.Join(nexusDir, "package.json"), `{"name":"@nexus/cli","version":"9.9.9"}`)
	if withKey {
		mustWrite(t, filepath.Join(nexusDir, "bin", "nexus-key-export.mjs"), "process.stdout.write('fw_test_key\\n');\n")
	}
	mustMkdir(t, filepath.Join(home, ".nexus"))
	if withCatalog {
		raw, err := json.Marshal(fixtureCatalog())
		if err != nil {
			t.Fatal(err)
		}
		mustWrite(t, filepath.Join(home, ".nexus", "catalog-cache.json"), string(raw))
	}
	return &testEnv{
		root:       root,
		home:       home,
		nexusDir:   nexusDir,
		ompDir:     ompDir,
		modelsPath: filepath.Join(ompDir, "models.yml"),
		configPath: filepath.Join(ompDir, "config.yml"),
	}
}

func mustMkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustWrite(t *testing.T, file, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (e *testEnv) run(args ...string) (int, string, string) {
	full := append([]string{}, args...)
	full = append(full, "--home", e.home, "--nexus-dir", e.nexusDir)
	var stdout, stderr bytes.Buffer
	code := run(full, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func (e *testEnv) readYAML(t *testing.T, file string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var out map[string]any
	if err := yaml.Unmarshal(raw, &out); err != nil {
		t.Fatalf("parse %s: %v", file, err)
	}
	return out
}

func mapAt(t *testing.T, root map[string]any, keys ...string) map[string]any {
	t.Helper()
	current := root
	for _, key := range keys {
		next, ok := current[key].(map[string]any)
		if !ok {
			t.Fatalf("missing map at %v", keys)
		}
		current = next
	}
	return current
}

func listAt(t *testing.T, root map[string]any, keys ...string) []any {
	t.Helper()
	parent := mapAt(t, root, keys[:len(keys)-1]...)
	items, ok := parent[keys[len(keys)-1]].([]any)
	if !ok {
		t.Fatalf("missing list at %v", keys)
	}
	return items
}

func modelIDs(items []any) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		model, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if id, ok := model["id"].(string); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

func TestOnRegistersCatalogAndDisablesFireworks(t *testing.T) {
	env := setupEnv(t, true, true)
	code, stdout, stderr := env.run("on", "--default")
	if code != 0 {
		t.Fatalf("on failed: %s %s", stdout, stderr)
	}
	models := env.readYAML(t, env.modelsPath)
	nexus := mapAt(t, models, "providers", "nexus")
	ids := modelIDs(listAt(t, nexus, "models"))
	want := []string{"auto", "glm-5p4", "glm-latest"}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("model ids = %v, want %v", ids, want)
	}
	if _, ok := mapAt(t, models, "providers")["fireworks"]; ok {
		t.Fatal("fireworks provider should be absent")
	}
	if key, _ := nexus["apiKey"].(string); !strings.Contains(key, "nexus-key-export.mjs") {
		t.Fatalf("unexpected apiKey: %q", key)
	}
	headers := mapAt(t, nexus, "headers")
	if headers["X-Title"] != "OMP" || headers["HTTP-Referer"] != "nexus/v9.9.9" {
		t.Fatalf("unexpected headers: %v", headers)
	}
	glm54 := listAt(t, nexus, "models")[1].(map[string]any)
	if glm54["name"] != "GLM-5.4" || glm54["contextWindow"] != 1048576 {
		t.Fatalf("unexpected glm-5p4 model: %v", glm54)
	}
	if ids := glm54["input"]; len(ids.([]any)) != 2 {
		t.Fatalf("unexpected input modalities: %v", ids)
	}
	cost := glm54["cost"].(map[string]any)
	if cost["input"] != 1.4 || cost["cacheRead"] != 0.26 {
		t.Fatalf("unexpected cost: %v", cost)
	}
	latest := listAt(t, nexus, "models")[2].(map[string]any)
	if latest["contextWindow"] != 1048576 {
		t.Fatalf("router context should resolve from base model: %v", latest)
	}

	config := env.readYAML(t, env.configPath)
	if mapAt(t, config, "modelRoles")["default"] != "nexus/auto" {
		t.Fatalf("unexpected default role: %v", config)
	}

	code, statusOut, statusErr := env.run("status")
	if code != 0 {
		t.Fatalf("status exit = %d: %s %s", code, statusOut, statusErr)
	}
	if !strings.Contains(statusOut, "providers.nexus    : on (3 models)") {
		t.Fatalf("status output missing model count: %s", statusOut)
	}
	if !strings.Contains(statusOut, "providers.fireworks : off") {
		t.Fatalf("status output should report fireworks off: %s", statusOut)
	}
}

func TestWithFireworksToggle(t *testing.T) {
	env := setupEnv(t, true, true)
	code, _, stderr := env.run("on", "--with-fireworks")
	if code != 0 {
		t.Fatalf("on --with-fireworks failed: %s", stderr)
	}
	models := env.readYAML(t, env.modelsPath)
	fireworks := mapAt(t, models, "providers", "fireworks")
	if key, _ := fireworks["apiKey"].(string); !strings.Contains(key, "nexus-key-export.mjs") {
		t.Fatalf("unexpected fireworks apiKey: %v", fireworks)
	}
	code, _, stderr = env.run("on")
	if code != 0 {
		t.Fatalf("plain on failed: %s", stderr)
	}
	models = env.readYAML(t, env.modelsPath)
	if _, ok := mapAt(t, models, "providers")["fireworks"]; ok {
		t.Fatal("plain on should remove managed fireworks provider")
	}
	if got := len(listAt(t, models, "providers", "nexus", "models")); got != 3 {
		t.Fatalf("nexus model count = %d, want 3", got)
	}
}

func TestOffRestoresDefaultAndPreservesOtherProviders(t *testing.T) {
	env := setupEnv(t, true, true)
	mustWrite(t, env.modelsPath, strings.Join([]string{
		"providers:",
		"  keepme:",
		"    apiKey: keep",
		"  nexus:",
		"    apiKey: old",
		"    models:",
		"      - id: auto",
		"      - id: my-custom-model",
		"        name: Mine",
		"",
	}, "\n"))
	mustWrite(t, env.configPath, "modelRoles:\n  default: user/model\n  smol: other/smol\n")

	code, _, stderr := env.run("on", "--default")
	if code != 0 {
		t.Fatalf("on failed: %s", stderr)
	}
	models := env.readYAML(t, env.modelsPath)
	ids := modelIDs(listAt(t, models, "providers", "nexus", "models"))
	found := false
	for _, id := range ids {
		if id == "my-custom-model" {
			found = true
		}
	}
	if !found {
		t.Fatalf("custom model not preserved: %v", ids)
	}
	if mapAt(t, models, "providers", "keepme")["apiKey"] != "keep" {
		t.Fatalf("keepme provider changed: %v", models)
	}

	code, _, stderr = env.run("off")
	if code != 0 {
		t.Fatalf("off failed: %s", stderr)
	}
	models = env.readYAML(t, env.modelsPath)
	if _, ok := mapAt(t, models, "providers")["nexus"]; ok {
		t.Fatal("nexus provider should be removed")
	}
	if mapAt(t, models, "providers", "keepme")["apiKey"] != "keep" {
		t.Fatalf("keepme provider changed after off: %v", models)
	}
	config := env.readYAML(t, env.configPath)
	if mapAt(t, config, "modelRoles")["default"] != "user/model" {
		t.Fatalf("default role not restored: %v", config)
	}
	if mapAt(t, config, "modelRoles")["smol"] != "other/smol" {
		t.Fatalf("smol role changed: %v", config)
	}
}

func TestMissingCatalogStillWiresAuto(t *testing.T) {
	env := setupEnv(t, false, true)
	code, stdout, stderr := env.run("on")
	if code != 0 {
		t.Fatalf("on failed: %s %s", stdout, stderr)
	}
	if !strings.Contains(stdout, "catalog cache missing") {
		t.Fatalf("expected catalog cache note, got: %s", stdout)
	}
	models := env.readYAML(t, env.modelsPath)
	ids := modelIDs(listAt(t, models, "providers", "nexus", "models"))
	if len(ids) != 1 || ids[0] != "auto" {
		t.Fatalf("model ids = %v, want [auto]", ids)
	}
}

func TestMissingKeyExportScriptFailsWithoutWriting(t *testing.T) {
	env := setupEnv(t, true, false)
	code, _, stderr := env.run("on")
	if code == 0 {
		t.Fatal("on should fail when key export script is missing")
	}
	if !strings.Contains(stderr, "Nexus key export script not found") {
		t.Fatalf("unexpected stderr: %s", stderr)
	}
	if _, err := os.Stat(env.modelsPath); err == nil {
		t.Fatal("models.yml should not be written on failure")
	}
}

func TestCatalogUpdateReplacesGeneratedAndKeepsCustom(t *testing.T) {
	env := setupEnv(t, true, true)
	mustWrite(t, env.modelsPath, "providers:\n  nexus:\n    models:\n      - id: auto\n      - id: my-custom\n        name: Mine\n")
	code, _, stderr := env.run("on", "--default")
	if code != 0 {
		t.Fatalf("on failed: %s", stderr)
	}

	catalog := fixtureCatalog()
	snapshot := catalog["snapshot"].(map[string]any)
	snapshot["entries"] = []any{
		map[string]any{"id": "auto", "shortId": "auto", "displayName": "Nexus Auto", "kind": "serverless"},
		map[string]any{"id": "accounts/fireworks/models/model-b", "shortId": "model-b", "displayName": "B", "kind": "serverless"},
	}
	raw, _ := json.Marshal(catalog)
	mustWrite(t, filepath.Join(env.home, ".nexus", "catalog-cache.json"), string(raw))

	code, _, stderr = env.run("on")
	if code != 0 {
		t.Fatalf("second on failed: %s", stderr)
	}
	models := env.readYAML(t, env.modelsPath)
	ids := modelIDs(listAt(t, models, "providers", "nexus", "models"))
	if strings.Join(ids, ",") != "auto,model-b,my-custom" {
		t.Fatalf("model ids = %v, want auto,model-b,my-custom", ids)
	}
	config := env.readYAML(t, env.configPath)
	if mapAt(t, config, "modelRoles")["default"] != "nexus/auto" {
		t.Fatalf("default role should remain nexus/auto: %v", config)
	}
}

func TestVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--version"}, &stdout, &stderr); code != 0 {
		t.Fatalf("version failed: %s", stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != version {
		t.Fatalf("version = %q, want %q", stdout.String(), version)
	}
}
