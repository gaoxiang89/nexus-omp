#!/usr/bin/env node
/**
 * nexus-omp.mjs — wire oh-my-pi (omp) to Nexus CLI's Fireworks routing.
 *
 * Works on Windows, macOS, and Linux wherever Nexus CLI and omp are installed.
 * It edits omp's config files only:
 *   ~/.omp/agent/models.yml   providers.nexus (auto) + providers.fireworks
 *   ~/.omp/agent/config.yml   optional modelRoles.default (--default / --model)
 *
 * The API key is never written to disk: omp runs Nexus's own
 * bin/nexus-key-export.mjs on every session start, so a later `nexus login`
 * (or key rotation) is picked up automatically on the next omp session.
 *
 * Usage:
 *   node nexus-omp.mjs on [--default] [--model nexus/auto] [--with-fireworks]
 *   node nexus-omp.mjs off
 *   node nexus-omp.mjs status
 *   node nexus-omp.mjs help
 *
 * Options:
 *   --home <dir>        Home directory (default: os.homedir()).
 *   --omp-dir <dir>     omp agent dir (default: PI_CODING_AGENT_DIR or ~/.omp/agent).
 *   --nexus-dir <dir>   Nexus setup-cli package dir
 *                       (default: ~/.nexus/cli/packages/setup-cli).
 */
import { spawnSync } from "node:child_process";
import { createRequire } from "node:module";
import { existsSync, readFileSync } from "node:fs";
import {
  chmod,
  copyFile,
  mkdir,
  readFile,
  rename,
  stat,
  unlink,
  writeFile,
} from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import process from "node:process";
import { pathToFileURL } from "node:url";

const VERSION = "0.1.1";
const FIREWORKS_BASE_URL = "https://api.fireworks.ai/inference/v1";
const AUTO_MODEL = Object.freeze({
  id: "auto",
  name: "Nexus Auto",
  reasoning: true,
  input: ["text", "image"],
  contextWindow: 1048575,
  maxTokens: 131072,
  compat: { promptCacheSessionHeader: "x-session-affinity" },
});
const USAGE = `nexus-omp: wire oh-my-pi (omp) to Nexus CLI's Fireworks key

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

Install: npm install -g nexus-omp (or npx nexus-omp ...)
Prerequisites: Nexus CLI installed and signed in (\`nexus login\`), omp installed.
After \`nexus login\` again, the next omp session uses the new key automatically.`;

function fail(message) {
  process.stderr.write(`nexus-omp: ${message}\n`);
  process.exit(1);
}

function parseArgs(argv) {
  const args = {
    action: "help",
    home: os.homedir(),
    ompDir: "",
    nexusDir: "",
    setDefault: false,
    defaultModel: "nexus/auto",
    withFireworks: false,
  };
  const positional = [];
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === "--help" || arg === "-h") {
      args.action = "help";
      return args;
    }
    if (arg === "--version" || arg === "-V") {
      args.action = "version";
      return args;
    }
    if (arg === "--default" || arg === "--set-default") {
      args.setDefault = true;
      continue;
    }
    if (arg === "--with-fireworks") {
      args.withFireworks = true;
      continue;
    }
    if (arg === "--no-fireworks") {
      args.withFireworks = false;
      continue;
    }
    if (arg.startsWith("-")) {
      const key = arg.replace(/^--/, "");
      const value = argv[i + 1];
      if (!value || value.startsWith("-")) fail(`missing value for ${arg}`);
      i += 1;
      switch (key) {
        case "home": args.home = value; break;
        case "omp-dir": args.ompDir = value; break;
        case "nexus-dir": args.nexusDir = value; break;
        case "model":
          args.defaultModel = value;
          args.setDefault = true;
          break;
        default: fail(`unknown option ${arg} (try \`nexus-omp help\`)`);
      }
      continue;
    }
    positional.push(arg);
  }
  if (positional.length > 1) fail(`unexpected argument: ${positional[1]}`);
  if (positional[0]) args.action = positional[0];
  if (!["on", "off", "status", "help", "version"].includes(args.action)) {
    fail(`unknown command ${args.action} (try \`nexus-omp help\`)`);
  }
  return args;
}

function resolvePaths(args) {
  const home = path.resolve(args.home);
  const ompDir = args.ompDir
    ? path.resolve(args.ompDir)
    : (process.env.PI_CODING_AGENT_DIR
      ? path.resolve(process.env.PI_CODING_AGENT_DIR)
      : path.join(home, ".omp", "agent"));
  const nexusDir = args.nexusDir
    ? path.resolve(args.nexusDir)
    : path.join(home, ".nexus", "cli", "packages", "setup-cli");
  return {
    home,
    ompDir,
    nexusDir,
    modelsPath: path.join(ompDir, "models.yml"),
    configPath: path.join(ompDir, "config.yml"),
    keyScript: path.join(nexusDir, "bin", "nexus-key-export.mjs"),
    statePath: path.join(ompDir, ".nexus-omp-state.json"),
  };
}

function toPosix(p) {
  return p.replace(/\\/g, "/");
}

/** Double-quote for omp's `!command` shell (bash on every platform). */
function shQuote(value) {
  return `"${value.replace(/[\\"$\x60]/g, (ch) => `\\${ch}`)}"`;
}

function buildKeyCommand({ keyScript, home }) {
  const node = toPosix(process.execPath);
  const script = toPosix(keyScript);
  const homePosix = toPosix(home);
  return `!${shQuote(node)} ${shQuote(script)} --home ${shQuote(homePosix)} key export --stored-only`;
}

function isOurKeyCommand(value) {
  return typeof value === "string"
    && value.startsWith("!")
    && value.includes("nexus-key-export.mjs")
    && /key\s+export\s+--stored-only/.test(value);
}

async function loadYaml(nexusDir) {
  try {
    return await import("yaml");
  } catch (packageError) {
    // Fallback for a single-file copy placed beside an existing Nexus CLI install.
    const pkgPath = path.join(nexusDir, "package.json");
    if (!existsSync(pkgPath)) {
      fail(`cannot load the yaml package (${packageError.message}). Install this tool via npm, or pass --nexus-dir <setup-cli dir>.`);
    }
    try {
      return createRequire(pkgPath)("yaml");
    } catch (nexusError) {
      fail(`cannot load the yaml package: ${packageError.message}; Nexus fallback: ${nexusError.message}`);
    }
  }
}

function nexusVersion(nexusDir) {
  try {
    const pkg = JSON.parse(readFileSync(path.join(nexusDir, "package.json"), "utf8"));
    return typeof pkg.version === "string" ? pkg.version : "cli";
  } catch {
    return "cli";
  }
}

async function readTextIfExists(file) {
  try {
    return await readFile(file, "utf8");
  } catch (error) {
    if (error?.code === "ENOENT") return null;
    throw error;
  }
}

async function writeFileAtomic(file, text) {
  await mkdir(path.dirname(file), { recursive: true });
  const previous = await stat(file).catch(() => null);
  const mode = previous ? previous.mode & 0o777 : 0o644;
  const tmp = `${file}.tmp-${process.pid}-${Date.now()}`;
  await writeFile(tmp, text, { encoding: "utf8", mode });
  try {
    await rename(tmp, file);
  } catch (error) {
    // Some Windows filesystems/AV filters reject rename-over-existing (EPERM).
    if (!["EPERM", "EACCES", "EEXIST", "EBUSY"].includes(error?.code)) {
      await unlink(tmp).catch(() => {});
      throw error;
    }
    if (previous) await unlink(file).catch(() => {});
    try {
      await rename(tmp, file);
    } catch {
      await writeFile(file, text, { encoding: "utf8", mode });
      await unlink(tmp).catch(() => {});
    }
  }
  if (previous) await chmod(file, mode).catch(() => {});
}

async function backupOnce(file) {
  if (!existsSync(file)) return null;
  const backup = `${file}.nexus-omp.bak`;
  if (!existsSync(backup)) {
    await copyFile(file, backup);
    return backup;
  }
  return backup;
}

function blockNode(doc, YAML, value) {
  const node = doc.createNode(value);
  const walk = (item) => {
    if (YAML.isMap(item)) {
      item.flow = false;
      for (const pair of item.items) walk(pair.value);
    } else if (YAML.isSeq(item)) {
      item.flow = false;
      for (const entry of item.items) walk(entry);
    }
  };
  walk(node);
  return node;
}

function ensureMap(doc, YAML, keyPath) {
  const current = doc.getIn(keyPath, true);
  if (!YAML.isMap(current)) {
    doc.setIn(keyPath, blockNode(doc, YAML, {}));
  }
}

function plain(node) {
  if (node && typeof node.toJSON === "function") return node.toJSON();
  return node;
}

function parseYamlDoc(YAML, text, file) {
  const empty = !text || !text.trim();
  const doc = YAML.parseDocument(empty ? "" : text);
  if (doc.errors && doc.errors.length > 0) {
    fail(`cannot parse ${file}: ${doc.errors[0].message}`);
  }
  if (empty) {
    doc.contents = blockNode(doc, YAML, {});
  }
  if (!doc.contents || !YAML.isMap(doc.contents)) {
    fail(`${file} must contain a YAML map at the top level`);
  }
  doc.contents.flow = false;
  return doc;
}

function checkStoredKey(paths) {
  if (!existsSync(paths.keyScript)) {
    return { ok: false, error: `Nexus key export script not found: ${paths.keyScript}` };
  }
  const result = spawnSync(process.execPath, [
    paths.keyScript,
    "--home",
    paths.home,
    "key",
    "export",
    "--stored-only",
  ], { encoding: "utf8", timeout: 30000, env: process.env });
  if (result.error) return { ok: false, error: result.error.message };
  if (result.status !== 0) {
    return { ok: false, error: (result.stderr || "").trim() || `key export exited ${result.status}` };
  }
  const key = (result.stdout || "").trim();
  return key ? { ok: true } : { ok: false, error: "key export printed no key" };
}

async function readState(paths) {
  const text = await readTextIfExists(paths.statePath);
  if (!text) return null;
  try {
    const state = JSON.parse(text);
    return state && typeof state === "object" ? state : null;
  } catch {
    return null;
  }
}

async function writeState(paths, state) {
  if (state === null) {
    await unlink(paths.statePath).catch(() => {});
    return;
  }
  await writeFileAtomic(paths.statePath, `${JSON.stringify(state, null, 2)}\n`);
}

async function loadNexusCatalogModels(paths) {
  const cacheFile = path.join(paths.home, ".nexus", "catalog-cache.json");
  const snapshotFromDisk = async () => {
    const raw = await readTextIfExists(cacheFile);
    if (!raw) return null;
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === "object" ? (parsed.snapshot ?? parsed) : null;
  };
  const buildFromSnapshot = (snapshot, metaFor) => {
    if (!snapshot || !Array.isArray(snapshot.entries)) return [];
    const seen = new Set(["auto"]);
    const models = [];
    for (const entry of snapshot.entries) {
      const fullId = typeof entry?.id === "string" ? entry.id : "";
      if (!fullId) continue;
      const shortId = typeof entry.shortId === "string" && entry.shortId
        ? entry.shortId
        : fullId.split("/").pop();
      if (!shortId || seen.has(shortId)) continue;
      if (shortId === "auto" || shortId === "auto-instant" || shortId === "firerouter") continue;
      seen.add(shortId);
      const meta = metaFor(entry, fullId, shortId);
      if (!meta) continue;
      models.push({
        id: shortId,
        name: typeof entry.displayName === "string" && entry.displayName ? entry.displayName : shortId,
        reasoning: true,
        input: meta.input,
        contextWindow: meta.contextWindow,
        maxTokens: meta.maxTokens,
        ...(meta.cost ? { cost: meta.cost } : {}),
        compat: { promptCacheSessionHeader: "x-session-affinity" },
      });
    }
    return models;
  };
  try {
    const cacheMod = await import(pathToFileURL(path.join(paths.nexusDir, "lib/fireworks/serverless-catalog-cache.mjs")).href);
    const specsMod = await import(pathToFileURL(path.join(paths.nexusDir, "lib/fireworks/model-specs.mjs")).href);
    const cache = cacheMod.readCatalogCache(paths.home);
    const snapshot = cache?.snapshot ?? await snapshotFromDisk();
    if (!snapshot) {
      return { models: [], note: "Nexus catalog cache missing; run `nexus model list` once to populate it" };
    }
    cacheMod.setServerlessCatalogSnapshot(snapshot);
    const models = buildFromSnapshot(snapshot, (entry, fullId) => {
      const limits = specsMod.lookupFireworksModelLimits(fullId);
      return {
        input: specsMod.fireworksInputModalities(limits),
        contextWindow: limits.contextWindow,
        maxTokens: limits.maxTokens,
        cost: specsMod.lookupFireworksModelCost(fullId) ?? null,
      };
    });
    return { models, note: models.length === 0 ? "Nexus catalog cache has no models" : "" };
  } catch (error) {
    // Fall back to the raw persisted snapshot if Nexus's internal module paths change.
    try {
      const snapshot = await snapshotFromDisk();
      if (!snapshot) return { models: [], note: "Nexus catalog cache missing" };
      const mapFrom = (pairs) => new Map(Array.isArray(pairs) ? pairs : []);
      const contexts = mapFrom(snapshot.contextLengthById);
      const modalities = mapFrom(snapshot.inputModalitiesById);
      const pricing = mapFrom(snapshot.pricingById);
      const routerBase = mapFrom(snapshot.routerBaseModelById);
      const models = buildFromSnapshot(snapshot, (_entry, fullId) => {
        const base = routerBase.get(fullId) ?? fullId;
        const price = pricing.get(fullId) ?? pricing.get(base) ?? null;
        return {
          input: modalities.get(fullId) ?? modalities.get(base) ?? ["text"],
          contextWindow: contexts.get(fullId) ?? contexts.get(base) ?? 1000000,
          maxTokens: 131072,
          cost: price
            ? { input: price.input, output: price.output, cacheRead: price.cachedInput ?? 0, cacheWrite: 0 }
            : null,
        };
      });
      return { models, note: models.length === 0 ? "Nexus catalog cache has no models" : "" };
    } catch {
      return { models: [], note: `Nexus catalog unavailable (${error?.message ?? error})` };
    }
  }
}

async function runOn(args, paths) {
  if (!existsSync(paths.keyScript)) {
    fail(`Nexus key export script not found at ${paths.keyScript}.\n`
      + "Install Nexus CLI first, or pass --nexus-dir <path-to-setup-cli>.");
  }
  const keyCheck = checkStoredKey(paths);
  const YAML = await loadYaml(paths.nexusDir);
  const referer = `nexus/v${nexusVersion(paths.nexusDir)}`;
  const keyCommand = buildKeyCommand(paths);
  const catalog = await loadNexusCatalogModels(paths);
  const catalogModels = catalog.models;
  const catalogIds = catalogModels.map((model) => model.id);
  const previousState = await readState(paths);
  const priorCatalogIds = new Set(
    previousState?.wiredBy === "nexus-omp" && Array.isArray(previousState.catalogIds)
      ? previousState.catalogIds
      : [],
  );

  const modelsText = await readTextIfExists(paths.modelsPath);
  const modelsBackup = await backupOnce(paths.modelsPath);
  const doc = parseYamlDoc(YAML, modelsText, paths.modelsPath);

  ensureMap(doc, YAML, ["providers"]);
  ensureMap(doc, YAML, ["providers", "nexus"]);
  doc.setIn(["providers", "nexus", "baseUrl"], FIREWORKS_BASE_URL);
  doc.setIn(["providers", "nexus", "api"], "openai-completions");
  doc.setIn(["providers", "nexus", "apiKey"], keyCommand);
  ensureMap(doc, YAML, ["providers", "nexus", "headers"]);
  doc.setIn(["providers", "nexus", "headers", "X-Title"], "OMP");
  doc.setIn(["providers", "nexus", "headers", "HTTP-Referer"], referer);
  const existingModels = plain(doc.getIn(["providers", "nexus", "models"]));
  const generatedIds = new Set(["auto", ...catalogIds]);
  const preservedModels = Array.isArray(existingModels)
    ? existingModels.filter((model) => model && typeof model === "object"
      && typeof model.id === "string"
      && !generatedIds.has(model.id)
      && !priorCatalogIds.has(model.id))
    : [];
  const allNexusModels = [{ ...AUTO_MODEL }, ...catalogModels, ...preservedModels];
  doc.setIn(["providers", "nexus", "models"], blockNode(doc, YAML, allNexusModels));

  if (args.withFireworks) {
    ensureMap(doc, YAML, ["providers", "fireworks"]);
    doc.setIn(["providers", "fireworks", "apiKey"], keyCommand);
    ensureMap(doc, YAML, ["providers", "fireworks", "headers"]);
    doc.setIn(["providers", "fireworks", "headers", "X-Title"], "OMP");
    doc.setIn(["providers", "fireworks", "headers", "HTTP-Referer"], referer);
  } else {
    // Drop our apiKey/headers so omp hides its built-in Fireworks catalog and
    // the picker only offers Nexus models. Keep a user's own fireworks config.
    const fwKey = plain(doc.getIn(["providers", "fireworks", "apiKey"]));
    if (isOurKeyCommand(fwKey)) {
      doc.deleteIn(["providers", "fireworks", "apiKey"]);
      const headers = doc.getIn(["providers", "fireworks", "headers"], true);
      if (YAML.isMap(headers)) {
        if (plain(headers.get("X-Title")) === "OMP") {
          doc.deleteIn(["providers", "fireworks", "headers", "X-Title"]);
        }
        const fwReferer = plain(headers.get("HTTP-Referer"));
        if (typeof fwReferer === "string" && fwReferer.startsWith("nexus/")) {
          doc.deleteIn(["providers", "fireworks", "headers", "HTTP-Referer"]);
        }
        const remaining = doc.getIn(["providers", "fireworks", "headers"], true);
        if (YAML.isMap(remaining) && remaining.items.length === 0) {
          doc.deleteIn(["providers", "fireworks", "headers"]);
        }
      }
      const fw = doc.getIn(["providers", "fireworks"], true);
      if (YAML.isMap(fw) && fw.items.length === 0) {
        doc.deleteIn(["providers", "fireworks"]);
      }
    }
  }

  await writeFileAtomic(paths.modelsPath, doc.toString({ lineWidth: 0 }));

  const state = previousState && previousState.wiredBy === "nexus-omp"
    ? { ...previousState, catalogIds }
    : { wiredBy: "nexus-omp", catalogIds };
  let defaultNote = "";
  if (args.setDefault) {
    const model = args.defaultModel.trim();
    if (!model) fail("--model requires a value like nexus/auto");
    const configText = await readTextIfExists(paths.configPath);
    const configBackup = await backupOnce(paths.configPath);
    const configDoc = parseYamlDoc(YAML, configText, paths.configPath);
    ensureMap(configDoc, YAML, ["modelRoles"]);
    const currentDefault = plain(configDoc.getIn(["modelRoles", "default"], true));
    if (state.setDefault === undefined) {
      state.hadPreviousDefault = currentDefault !== undefined;
      state.previousDefault = currentDefault !== undefined ? currentDefault : null;
    }
    state.setDefault = model;
    configDoc.setIn(["modelRoles", "default"], model);
    await writeFileAtomic(paths.configPath, configDoc.toString({ lineWidth: 0 }));
    defaultNote = `default modelRoles.default → ${model}${configBackup ? ` (backup: ${configBackup})` : ""}`;
  }
  await writeState(paths, state);

  process.stdout.write([
    "✓ omp wired to Nexus",
    `  ${paths.modelsPath}: providers.nexus (${allNexusModels.length} models${catalogModels.length ? `: auto + ${catalogModels.length} Nexus catalog` : ": auto"})${args.withFireworks ? " + providers.fireworks" : " (fireworks provider off; pass --with-fireworks to keep it)"}${modelsBackup ? ` (backup: ${modelsBackup})` : ""}`,
    defaultNote ? `  ${paths.configPath}: ${defaultNote}` : "  default model unchanged (pass --default or --model nexus/auto to switch)",
    !keyCheck.ok ? `  note: no stored Nexus key right now (${keyCheck.error}); run \`nexus login\` before starting omp` : "",
    catalog.note ? `  note: ${catalog.note}` : "",
    "  key source: Nexus stored key, resolved per omp session (next `nexus login` is picked up automatically)",
    "  verify: omp models nexus && omp --model nexus/auto",
  ].filter(Boolean).join("\n").concat("\n"));
}

async function runOff(paths) {
  const YAML = await loadYaml(paths.nexusDir);
  const removed = [];

  const modelsText = await readTextIfExists(paths.modelsPath);
  if (modelsText !== null) {
    const doc = parseYamlDoc(YAML, modelsText, paths.modelsPath);
    const nxKey = plain(doc.getIn(["providers", "nexus", "apiKey"]));
    if (isOurKeyCommand(nxKey)) {
      doc.deleteIn(["providers", "nexus"]);
      removed.push("providers.nexus");
    }
    const fwKey = plain(doc.getIn(["providers", "fireworks", "apiKey"]));
    if (isOurKeyCommand(fwKey)) {
      doc.deleteIn(["providers", "fireworks", "apiKey"]);
      const headers = doc.getIn(["providers", "fireworks", "headers"], true);
      if (YAML.isMap(headers)) {
        const title = plain(headers.get("X-Title"));
        const referer = plain(headers.get("HTTP-Referer"));
        if (title === "OMP") doc.deleteIn(["providers", "fireworks", "headers", "X-Title"]);
        if (typeof referer === "string" && referer.startsWith("nexus/")) {
          doc.deleteIn(["providers", "fireworks", "headers", "HTTP-Referer"]);
        }
        const remainingHeaders = doc.getIn(["providers", "fireworks", "headers"], true);
        if (YAML.isMap(remainingHeaders) && remainingHeaders.items.length === 0) {
          doc.deleteIn(["providers", "fireworks", "headers"]);
        }
      }
      const fw = doc.getIn(["providers", "fireworks"], true);
      if (YAML.isMap(fw) && fw.items.length === 0) {
        doc.deleteIn(["providers", "fireworks"]);
      }
      removed.push("providers.fireworks key/headers");
    }
    if (removed.length > 0) {
      await writeFileAtomic(paths.modelsPath, doc.toString({ lineWidth: 0 }));
    }
  }

  const state = await readState(paths);
  let restoredDefault = "";
  if (state && state.wiredBy === "nexus-omp") {
    const configText = state.setDefault !== undefined ? await readTextIfExists(paths.configPath) : null;
    if (configText !== null) {
      const configDoc = parseYamlDoc(YAML, configText, paths.configPath);
      const currentDefault = plain(configDoc.getIn(["modelRoles", "default"], true));
      if (currentDefault === state.setDefault) {
        if (state.hadPreviousDefault && state.previousDefault !== null && state.previousDefault !== undefined) {
          configDoc.setIn(["modelRoles", "default"], state.previousDefault);
          restoredDefault = `restored modelRoles.default → ${state.previousDefault}`;
        } else {
          configDoc.deleteIn(["modelRoles", "default"]);
          restoredDefault = "removed Nexus modelRoles.default";
        }
        await writeFileAtomic(paths.configPath, configDoc.toString({ lineWidth: 0 }));
      }
    }
    await writeState(paths, null);
  }

  if (removed.length === 0 && !restoredDefault) {
    process.stdout.write("omp is not wired to Nexus (nothing to remove).\n");
    return;
  }
  process.stdout.write([
    "✓ Removed Nexus wiring from omp",
    ...removed.map((item) => `  ${paths.modelsPath}: removed ${item}`),
    restoredDefault ? `  ${paths.configPath}: ${restoredDefault}` : "",
  ].filter(Boolean).join("\n").concat("\n"));
}

async function runStatus(paths) {
  const YAML = await loadYaml(paths.nexusDir);
  const keyCheck = checkStoredKey(paths);
  let nexusWired = false;
  let fireworksWired = false;
  let nexusModelCount = 0;
  let defaultModel = "(unset)";
  const modelsText = await readTextIfExists(paths.modelsPath);
  if (modelsText !== null) {
    try {
      const doc = parseYamlDoc(YAML, modelsText, paths.modelsPath);
      nexusWired = isOurKeyCommand(plain(doc.getIn(["providers", "nexus", "apiKey"])));
      fireworksWired = isOurKeyCommand(plain(doc.getIn(["providers", "fireworks", "apiKey"])));
      const nexusModels = plain(doc.getIn(["providers", "nexus", "models"]));
      nexusModelCount = Array.isArray(nexusModels) ? nexusModels.length : 0;
    } catch {
      // Parse/format errors are reported by the status lines below.
    }
  }
  const configText = await readTextIfExists(paths.configPath);
  if (configText !== null) {
    try {
      const configDoc = parseYamlDoc(YAML, configText, paths.configPath);
      const current = plain(configDoc.getIn(["modelRoles", "default"], true));
      if (current !== undefined && current !== null) defaultModel = String(current);
    } catch {
      defaultModel = "(config.yml unreadable)";
    }
  }
  process.stdout.write([
    `omp agent dir     : ${paths.ompDir}`,
    `models.yml        : ${existsSync(paths.modelsPath) ? paths.modelsPath : "(missing)"}`,
    `providers.nexus    : ${nexusWired ? "on" : "off"}${nexusWired ? ` (${nexusModelCount} model${nexusModelCount === 1 ? "" : "s"})` : ""}`,
    `providers.fireworks : ${fireworksWired ? "on" : "off (optional; pass --with-fireworks to enable)"}`,
    `default model     : ${defaultModel}`,
    `Nexus key export  : ${existsSync(paths.keyScript) ? paths.keyScript : `(missing: ${paths.keyScript})`}`,
    `stored key        : ${keyCheck.ok ? "OK" : `ERROR — ${keyCheck.error}`}`,
    "",
    keyCheck.ok && nexusWired
      ? "Ready: run `omp models nexus`, then `omp --model nexus/auto`."
      : "Not ready. Run `node nexus-omp.mjs on` (after `nexus login`).",
    "",
  ].join("\n"));
  process.exitCode = keyCheck.ok && nexusWired ? 0 : 1;
}

async function main() {
  const args = parseArgs(process.argv.slice(2));
  if (args.action === "help") {
    process.stdout.write(`${USAGE}\n`);
    return;
  }
  if (args.action === "version") {
    process.stdout.write(`${VERSION}\n`);
    return;
  }
  const paths = resolvePaths(args);
  if (args.action === "on") return runOn(args, paths);
  if (args.action === "off") return runOff(paths);
  return runStatus(paths);
}

main().catch((error) => fail(error?.stack || String(error)));
