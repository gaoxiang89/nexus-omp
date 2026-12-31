package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const version = "0.1.0"
const fireworksBaseURL = "https://api.fireworks.ai/inference/v1"

const usage = `nexus-omp: wire oh-my-pi (omp) to Nexus CLI's Fireworks key

Usage:
  nexus-omp on [--default] [--model <provider/model>] [--with-fireworks]
  nexus-omp off
  nexus-omp status
  nexus-omp help
  nexus-omp --version

Commands:
  on       Registers Nexus's serverless catalog (all models in ~/.nexus/catalog-cache.json)
           under the nexus provider. The built-in fireworks provider is removed/omitted
           by default so the picker only shows Nexus models; pass --with-fireworks to
           keep it (for Fireworks models outside the Nexus catalog).
           --default sets modelRoles.default (default: nexus/auto).
           --model <ref> selects the default model and implies --default.
  off      Remove only the providers/headers this tool manages and restore the
           previous default model.
  status   Show whether omp is wired to Nexus and whether a stored key resolves.

Options:
  --home <dir>       Home directory (default: current user's home).
  --omp-dir <dir>    omp agent dir (default: $PI_CODING_AGENT_DIR or ~/.omp/agent).
  --nexus-dir <dir>  Nexus setup-cli dir (default: ~/.nexus/cli/packages/setup-cli).

Install: use the release binary or install.sh (see GitHub releases); Node.js is
still required by Nexus CLI's key export script and by omp at session start.
Prerequisites: Nexus CLI installed and signed in (nexus login), omp installed.
After nexus login again, the next omp session uses the new key automatically.`

type options struct {
	action        string
	home          string
	ompDir        string
	nexusDir      string
	setDefault    bool
	defaultModel  string
	withFireworks bool
}

type paths struct {
	home       string
	ompDir     string
	nexusDir   string
	modelsPath string
	configPath string
	keyScript  string
	statePath  string
}

type state struct {
	WiredBy            string   `json:"wiredBy"`
	CatalogIDs         []string `json:"catalogIds"`
	HadPreviousDefault bool     `json:"hadPreviousDefault"`
	PreviousDefault    *string  `json:"previousDefault"`
	SetDefault         string   `json:"setDefault,omitempty"`
}

type keyCheck struct {
	OK  bool
	Err string
}

var keyExportSignature = regexp.MustCompile(`key\s+export\s+--stored-only`)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	opts, err := parseArgs(args)
	if err != nil {
		fmt.Fprintf(stderr, "nexus-omp: %v\n", err)
		return 1
	}
	switch opts.action {
	case "help":
		fmt.Fprintln(stdout, usage)
		return 0
	case "version":
		fmt.Fprintln(stdout, version)
		return 0
	}
	p, err := resolvePaths(opts)
	if err != nil {
		fmt.Fprintf(stderr, "nexus-omp: %v\n", err)
		return 1
	}
	switch opts.action {
	case "on":
		err = runOn(opts, p, stdout)
	case "off":
		err = runOff(p, stdout)
	case "status":
		return runStatus(p, stdout)
	default:
		fmt.Fprintf(stderr, "nexus-omp: unknown command %s (try `nexus-omp help`)\n", opts.action)
		return 1
	}
	if err != nil {
		fmt.Fprintf(stderr, "nexus-omp: %v\n", err)
		return 1
	}
	return 0
}

func parseArgs(args []string) (options, error) {
	opts := options{
		action:       "help",
		defaultModel: "nexus/auto",
	}
	var positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--help", "-h":
			opts.action = "help"
			return opts, nil
		case "--version", "-V":
			opts.action = "version"
			return opts, nil
		case "--default", "--set-default":
			opts.setDefault = true
			continue
		case "--with-fireworks":
			opts.withFireworks = true
			continue
		case "--no-fireworks":
			opts.withFireworks = false
			continue
		}
		if strings.HasPrefix(arg, "-") {
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return opts, fmt.Errorf("missing value for %s", arg)
			}
			value := args[i+1]
			i++
			switch strings.TrimPrefix(arg, "--") {
			case "home":
				opts.home = value
			case "omp-dir":
				opts.ompDir = value
			case "nexus-dir":
				opts.nexusDir = value
			case "model":
				opts.defaultModel = value
				opts.setDefault = true
			default:
				return opts, fmt.Errorf("unknown option %s (try `nexus-omp help`)", arg)
			}
			continue
		}
		positional = append(positional, arg)
	}
	if len(positional) > 1 {
		return opts, fmt.Errorf("unexpected argument: %s", positional[1])
	}
	if len(positional) == 1 {
		opts.action = positional[0]
	}
	switch opts.action {
	case "on", "off", "status", "help", "version":
	default:
		return opts, fmt.Errorf("unknown command %s (try `nexus-omp help`)", opts.action)
	}
	return opts, nil
}

func defaultHome() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	if home := os.Getenv("HOME"); home != "" {
		return home
	}
	return os.Getenv("USERPROFILE")
}

func resolvePaths(opts options) (paths, error) {
	home := opts.home
	if home == "" {
		home = defaultHome()
	}
	home, err := filepath.Abs(home)
	if err != nil {
		return paths{}, err
	}
	ompDir := opts.ompDir
	if ompDir == "" {
		if env := os.Getenv("PI_CODING_AGENT_DIR"); env != "" {
			ompDir = env
		} else {
			ompDir = filepath.Join(home, ".omp", "agent")
		}
	}
	ompDir, err = filepath.Abs(ompDir)
	if err != nil {
		return paths{}, err
	}
	nexusDir := opts.nexusDir
	if nexusDir == "" {
		nexusDir = filepath.Join(home, ".nexus", "cli", "packages", "setup-cli")
	}
	nexusDir, err = filepath.Abs(nexusDir)
	if err != nil {
		return paths{}, err
	}
	return paths{
		home:       home,
		ompDir:     ompDir,
		nexusDir:   nexusDir,
		modelsPath: filepath.Join(ompDir, "models.yml"),
		configPath: filepath.Join(ompDir, "config.yml"),
		keyScript:  filepath.Join(nexusDir, "bin", "nexus-key-export.mjs"),
		statePath:  filepath.Join(ompDir, ".nexus-omp-state.json"),
	}, nil
}

func toPosix(p string) string {
	return strings.ReplaceAll(p, `\`, `/`)
}

func shellQuote(value string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range value {
		if r == '\\' || r == '"' || r == '$' || r == '`' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('"')
	return b.String()
}

func resolveNodeExecutable() string {
	if v := strings.TrimSpace(os.Getenv("NEXUS_OMP_NODE")); v != "" {
		return v
	}
	name := "node"
	if runtime.GOOS == "windows" {
		name = "node.exe"
	}
	if p, err := exec.LookPath(name); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
		return p
	}
	if runtime.GOOS == "windows" {
		var candidates []string
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
			if base := os.Getenv(env); base != "" {
				candidates = append(candidates, filepath.Join(base, "nodejs", "node.exe"))
			}
		}
		if base := os.Getenv("LOCALAPPDATA"); base != "" {
			candidates = append(candidates, filepath.Join(base, "Programs", "nodejs", "node.exe"))
		}
		for _, candidate := range candidates {
			if _, err := os.Stat(candidate); err == nil {
				return candidate
			}
		}
	}
	return ""
}

func nodeForCommand() string {
	if node := resolveNodeExecutable(); node != "" {
		return node
	}
	return "node"
}

func buildKeyCommand(p paths) string {
	return "!" + shellQuote(toPosix(nodeForCommand())) + " " +
		shellQuote(toPosix(p.keyScript)) + " --home " + shellQuote(toPosix(p.home)) +
		" key export --stored-only"
}

func isOurKeyCommand(value string) bool {
	return strings.HasPrefix(value, "!") &&
		strings.Contains(value, "nexus-key-export.mjs") &&
		keyExportSignature.MatchString(value)
}

func checkStoredKey(p paths) keyCheck {
	if !fileExists(p.keyScript) {
		return keyCheck{Err: "Nexus key export script not found: " + p.keyScript}
	}
	node := resolveNodeExecutable()
	if node == "" {
		return keyCheck{Err: "node executable not found (set NEXUS_OMP_NODE or add Node.js to PATH)"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, p.keyScript, "--home", p.home, "key", "export", "--stored-only")
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return keyCheck{Err: msg}
	}
	if strings.TrimSpace(string(out)) == "" {
		return keyCheck{Err: "key export printed no key"}
	}
	return keyCheck{OK: true}
}

func fileExists(file string) bool {
	_, err := os.Stat(file)
	return err == nil
}

func readTextIfExists(file string) (string, bool, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", false, nil
		}
		return "", false, err
	}
	return string(raw), true, nil
}

func writeFileAtomic(file, text string) error {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(file); err == nil {
		mode = info.Mode().Perm()
	}
	tmp := fmt.Sprintf("%s.tmp-%d-%d", file, os.Getpid(), time.Now().UnixNano())
	if err := os.WriteFile(tmp, []byte(text), mode); err != nil {
		return err
	}
	if err := os.Rename(tmp, file); err != nil {
		_ = os.Remove(file)
		if err2 := os.Rename(tmp, file); err2 != nil {
			if err3 := os.WriteFile(file, []byte(text), mode); err3 != nil {
				_ = os.Remove(tmp)
				return err3
			}
			_ = os.Remove(tmp)
		}
	}
	_ = os.Chmod(file, mode)
	return nil
}

func backupOnce(file string) (string, error) {
	if !fileExists(file) {
		return "", nil
	}
	backup := file + ".nexus-omp.bak"
	if !fileExists(backup) {
		raw, err := os.ReadFile(file)
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(backup, raw, 0o644); err != nil {
			return "", err
		}
	}
	return backup, nil
}

func readState(p paths) *state {
	text, exists, err := readTextIfExists(p.statePath)
	if err != nil || !exists {
		return nil
	}
	var st state
	if err := json.Unmarshal([]byte(text), &st); err != nil {
		return nil
	}
	return &st
}

func writeState(p paths, st *state) error {
	if st == nil {
		err := os.Remove(p.statePath)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(p.statePath, string(raw)+"\n")
}

func nexusVersion(nexusDir string) string {
	raw, err := os.ReadFile(filepath.Join(nexusDir, "package.json"))
	if err != nil {
		return "cli"
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(raw, &pkg) != nil || strings.TrimSpace(pkg.Version) == "" {
		return "cli"
	}
	return pkg.Version
}

func autoModelNode() *yaml.Node {
	return modelNode(modelInfo{
		ID:            "auto",
		Name:          "Nexus Auto",
		Reasoning:     true,
		Input:         []string{"text", "image"},
		ContextWindow: 1048575,
		MaxTokens:     131072,
	})
}

func removeManagedFireworks(root *yaml.Node) bool {
	apiKey := scalarValue(getNode(root, "providers", "fireworks", "apiKey"))
	if !isOurKeyCommand(apiKey) {
		return false
	}
	deleteKey(root, "providers", "fireworks", "apiKey")
	if headers := getNode(root, "providers", "fireworks", "headers"); isMapNode(headers) {
		if scalarValue(getNode(headers, "X-Title")) == "OMP" {
			deleteKey(headers, "X-Title")
		}
		if referer := scalarValue(getNode(headers, "HTTP-Referer")); strings.HasPrefix(referer, "nexus/") {
			deleteKey(headers, "HTTP-Referer")
		}
		if len(headers.Content) == 0 {
			deleteKey(root, "providers", "fireworks", "headers")
		}
	}
	if fw := getNode(root, "providers", "fireworks"); isMapNode(fw) && len(fw.Content) == 0 {
		deleteKey(root, "providers", "fireworks")
	}
	return true
}

func runOn(opts options, p paths, stdout io.Writer) error {
	if !fileExists(p.keyScript) {
		return fmt.Errorf("Nexus key export script not found at %s.\nInstall Nexus CLI first, or pass --nexus-dir <path-to-setup-cli>.", p.keyScript)
	}
	keyCheck := checkStoredKey(p)
	referer := "nexus/v" + nexusVersion(p.nexusDir)
	keyCommand := buildKeyCommand(p)
	catalog := loadCatalogModels(p)
	previousState := readState(p)
	priorCatalogIDs := map[string]bool{}
	if previousState != nil && previousState.WiredBy == "nexus-omp" {
		for _, id := range previousState.CatalogIDs {
			priorCatalogIDs[id] = true
		}
	}

	modelsText, modelsExists, err := readTextIfExists(p.modelsPath)
	if err != nil {
		return err
	}
	modelsBackup := ""
	if modelsExists {
		modelsBackup, err = backupOnce(p.modelsPath)
		if err != nil {
			return err
		}
	}
	doc, err := parseYAMLDoc(modelsText)
	if err != nil {
		return fmt.Errorf("cannot parse %s: %w", p.modelsPath, err)
	}
	root := docRoot(doc)

	ensureMap(root, "providers")
	ensureMap(root, "providers", "nexus")
	setNode(root, newScalar(fireworksBaseURL), "providers", "nexus", "baseUrl")
	setNode(root, newScalar("openai-completions"), "providers", "nexus", "api")
	setNode(root, newQuotedScalar(keyCommand), "providers", "nexus", "apiKey")
	ensureMap(root, "providers", "nexus", "headers")
	setNode(root, newScalar("OMP"), "providers", "nexus", "headers", "X-Title")
	setNode(root, newScalar(referer), "providers", "nexus", "headers", "HTTP-Referer")

	existingModels := getNode(root, "providers", "nexus", "models")
	generatedIDs := map[string]bool{"auto": true}
	for _, m := range catalog.Models {
		generatedIDs[m.ID] = true
	}
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	seq.Content = append(seq.Content, autoModelNode())
	for _, m := range catalog.Models {
		seq.Content = append(seq.Content, modelNode(m))
	}
	if isSeqNode(existingModels) {
		for _, item := range existingModels.Content {
			id := nodeModelID(item)
			if id == "" || id == "auto" || generatedIDs[id] || priorCatalogIDs[id] {
				continue
			}
			seq.Content = append(seq.Content, item)
		}
	}
	setNode(root, seq, "providers", "nexus", "models")

	if opts.withFireworks {
		ensureMap(root, "providers", "fireworks")
		setNode(root, newQuotedScalar(keyCommand), "providers", "fireworks", "apiKey")
		ensureMap(root, "providers", "fireworks", "headers")
		setNode(root, newScalar("OMP"), "providers", "fireworks", "headers", "X-Title")
		setNode(root, newScalar(referer), "providers", "fireworks", "headers", "HTTP-Referer")
	} else {
		removeManagedFireworks(root)
	}

	modelsYAML, err := encodeYAMLDoc(doc)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(p.modelsPath, modelsYAML); err != nil {
		return err
	}

	st := &state{}
	if previousState != nil && previousState.WiredBy == "nexus-omp" {
		*st = *previousState
	}
	st.WiredBy = "nexus-omp"
	st.CatalogIDs = make([]string, 0, len(catalog.Models))
	for _, m := range catalog.Models {
		st.CatalogIDs = append(st.CatalogIDs, m.ID)
	}

	defaultNote := ""
	if opts.setDefault {
		model := strings.TrimSpace(opts.defaultModel)
		if model == "" {
			return fmt.Errorf("--model requires a value like nexus/auto")
		}
		configText, configExists, err := readTextIfExists(p.configPath)
		if err != nil {
			return err
		}
		configBackup := ""
		if configExists {
			configBackup, err = backupOnce(p.configPath)
			if err != nil {
				return err
			}
		}
		configDoc, err := parseYAMLDoc(configText)
		if err != nil {
			return fmt.Errorf("cannot parse %s: %w", p.configPath, err)
		}
		croot := docRoot(configDoc)
		ensureMap(croot, "modelRoles")
		currentDefault := getNode(croot, "modelRoles", "default")
		if st.SetDefault == "" {
			if currentDefault != nil && currentDefault.Kind == yaml.ScalarNode {
				st.HadPreviousDefault = true
				value := currentDefault.Value
				st.PreviousDefault = &value
			} else {
				st.HadPreviousDefault = false
				st.PreviousDefault = nil
			}
		}
		st.SetDefault = model
		setNode(croot, newScalar(model), "modelRoles", "default")
		configYAML, err := encodeYAMLDoc(configDoc)
		if err != nil {
			return err
		}
		if err := writeFileAtomic(p.configPath, configYAML); err != nil {
			return err
		}
		defaultNote = fmt.Sprintf("default modelRoles.default → %s", model)
		if configBackup != "" {
			defaultNote += fmt.Sprintf(" (backup: %s)", configBackup)
		}
	}
	if err := writeState(p, st); err != nil {
		return err
	}

	totalModels := 1 + len(catalog.Models) + (len(seq.Content) - 1 - len(catalog.Models))
	catalogPart := ": auto"
	if len(catalog.Models) > 0 {
		catalogPart = fmt.Sprintf(": auto + %d Nexus catalog", len(catalog.Models))
	}
	fireworksPart := " (fireworks provider off; pass --with-fireworks to keep it)"
	if opts.withFireworks {
		fireworksPart = " + providers.fireworks"
	}
	backupPart := ""
	if modelsBackup != "" {
		backupPart = fmt.Sprintf(" (backup: %s)", modelsBackup)
	}
	lines := []string{
		"✓ omp wired to Nexus",
		fmt.Sprintf("  %s: providers.nexus (%d models%s)%s%s", p.modelsPath, totalModels, catalogPart, fireworksPart, backupPart),
	}
	if defaultNote != "" {
		lines = append(lines, "  "+p.configPath+": "+defaultNote)
	} else {
		lines = append(lines, "  default model unchanged (pass --default or --model nexus/auto to switch)")
	}
	if !keyCheck.OK {
		lines = append(lines, fmt.Sprintf("  note: no stored Nexus key right now (%s); run `nexus login` before starting omp", keyCheck.Err))
	}
	if catalog.Note != "" {
		lines = append(lines, "  note: "+catalog.Note)
	}
	lines = append(lines,
		"  key source: Nexus stored key, resolved per omp session (next `nexus login` is picked up automatically)",
		"  verify: omp models nexus && omp --model nexus/auto",
	)
	fmt.Fprintln(stdout, strings.Join(lines, "\n"))
	return nil
}

func runOff(p paths, stdout io.Writer) error {
	var removed []string
	modelsText, exists, err := readTextIfExists(p.modelsPath)
	if err != nil {
		return err
	}
	if exists {
		doc, err := parseYAMLDoc(modelsText)
		if err != nil {
			return fmt.Errorf("cannot parse %s: %w", p.modelsPath, err)
		}
		root := docRoot(doc)
		if isOurKeyCommand(scalarValue(getNode(root, "providers", "nexus", "apiKey"))) {
			deleteKey(root, "providers", "nexus")
			removed = append(removed, "providers.nexus")
		}
		if removeManagedFireworks(root) {
			removed = append(removed, "providers.fireworks key/headers")
		}
		if len(removed) > 0 {
			text, err := encodeYAMLDoc(doc)
			if err != nil {
				return err
			}
			if err := writeFileAtomic(p.modelsPath, text); err != nil {
				return err
			}
		}
	}

	st := readState(p)
	restoredDefault := ""
	if st != nil && st.WiredBy == "nexus-omp" {
		if st.SetDefault != "" {
			configText, configExists, err := readTextIfExists(p.configPath)
			if err != nil {
				return err
			}
			if configExists {
				doc, err := parseYAMLDoc(configText)
				if err != nil {
					return fmt.Errorf("cannot parse %s: %w", p.configPath, err)
				}
				root := docRoot(doc)
				current := scalarValue(getNode(root, "modelRoles", "default"))
				if current == st.SetDefault {
					if st.HadPreviousDefault && st.PreviousDefault != nil {
						setNode(root, newScalar(*st.PreviousDefault), "modelRoles", "default")
						restoredDefault = "restored modelRoles.default → " + *st.PreviousDefault
					} else {
						deleteKey(root, "modelRoles", "default")
						restoredDefault = "removed Nexus modelRoles.default"
					}
					text, err := encodeYAMLDoc(doc)
					if err != nil {
						return err
					}
					if err := writeFileAtomic(p.configPath, text); err != nil {
						return err
					}
				}
			}
		}
		if err := writeState(p, nil); err != nil {
			return err
		}
	}

	if len(removed) == 0 && restoredDefault == "" {
		fmt.Fprintln(stdout, "omp is not wired to Nexus (nothing to remove).")
		return nil
	}
	lines := []string{"✓ Removed Nexus wiring from omp"}
	for _, item := range removed {
		lines = append(lines, fmt.Sprintf("  %s: removed %s", p.modelsPath, item))
	}
	if restoredDefault != "" {
		lines = append(lines, fmt.Sprintf("  %s: %s", p.configPath, restoredDefault))
	}
	fmt.Fprintln(stdout, strings.Join(lines, "\n"))
	return nil
}

func runStatus(p paths, stdout io.Writer) int {
	keyCheck := checkStoredKey(p)
	nexusWired := false
	fireworksWired := false
	nexusModelCount := 0
	defaultModel := "(unset)"

	if modelsText, exists, err := readTextIfExists(p.modelsPath); err == nil && exists {
		if doc, err := parseYAMLDoc(modelsText); err == nil {
			root := docRoot(doc)
			nexusWired = isOurKeyCommand(scalarValue(getNode(root, "providers", "nexus", "apiKey")))
			fireworksWired = isOurKeyCommand(scalarValue(getNode(root, "providers", "fireworks", "apiKey")))
			if models := getNode(root, "providers", "nexus", "models"); isSeqNode(models) {
				nexusModelCount = len(models.Content)
			}
		}
	}
	if configText, exists, err := readTextIfExists(p.configPath); err == nil && exists {
		if doc, err := parseYAMLDoc(configText); err == nil {
			if current := scalarValue(getNode(docRoot(doc), "modelRoles", "default")); current != "" {
				defaultModel = current
			}
		} else {
			defaultModel = "(config.yml unreadable)"
		}
	}

	keyExportLine := "(missing: " + p.keyScript + ")"
	if fileExists(p.keyScript) {
		keyExportLine = p.keyScript
	}
	keyLine := "OK"
	if !keyCheck.OK {
		keyLine = "ERROR — " + keyCheck.Err
	}
	providersNexus := "off"
	if nexusWired {
		providersNexus = fmt.Sprintf("on (%d model", nexusModelCount)
		if nexusModelCount == 1 {
			providersNexus += ")"
		} else {
			providersNexus += "s)"
		}
	}
	providersFireworks := "off (optional; pass --with-fireworks to enable)"
	if fireworksWired {
		providersFireworks = "on"
	}
	lines := []string{
		fmt.Sprintf("omp agent dir     : %s", p.ompDir),
		fmt.Sprintf("models.yml        : %s", func() string {
			if fileExists(p.modelsPath) {
				return p.modelsPath
			}
			return "(missing)"
		}()),
		fmt.Sprintf("providers.nexus    : %s", providersNexus),
		fmt.Sprintf("providers.fireworks : %s", providersFireworks),
		fmt.Sprintf("default model     : %s", defaultModel),
		fmt.Sprintf("Nexus key export  : %s", keyExportLine),
		fmt.Sprintf("stored key        : %s", keyLine),
		"",
	}
	if keyCheck.OK && nexusWired {
		lines = append(lines, "Ready: run `omp models nexus`, then `omp --model nexus/auto`.")
	} else {
		lines = append(lines, "Not ready. Run `nexus-omp on` (after `nexus login`).")
	}
	lines = append(lines, "")
	fmt.Fprintln(stdout, strings.Join(lines, "\n"))
	if keyCheck.OK && nexusWired {
		return 0
	}
	return 1
}
