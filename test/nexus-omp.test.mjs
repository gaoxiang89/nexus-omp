import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtemp, mkdir, readFile, rm, writeFile } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { parse } from "yaml";

const BIN = fileURLToPath(new URL("../bin/nexus-omp.mjs", import.meta.url));

function runCli(args, { home, nexusDir }) {
  const env = { ...process.env, HOME: home, USERPROFILE: home };
  delete env.PI_CODING_AGENT_DIR;
  return spawnSync(process.execPath, [
    BIN,
    ...args,
    "--home",
    home,
    "--nexus-dir",
    nexusDir,
  ], { encoding: "utf8", env });
}

function fixtureCatalog() {
  return {
    cachedAt: Date.now(),
    snapshot: {
      entries: [
        { id: "auto", shortId: "auto", displayName: "Nexus Auto", kind: "serverless" },
        { id: "accounts/fireworks/models/glm-5p4", shortId: "glm-5p4", displayName: "GLM-5.4", kind: "serverless" },
        { id: "accounts/fireworks/routers/glm-latest", shortId: "glm-latest", displayName: "GLM 5.3 (Latest)", kind: "serverless" },
        { id: "accounts/fireworks/routers/firerouter", shortId: "firerouter", displayName: "FireRouter", kind: "serverless" },
        { id: "auto-instant", shortId: "auto-instant", displayName: "Nexus Auto Instant", kind: "serverless" },
      ],
      pricingById: [
        ["accounts/fireworks/models/glm-5p4", { input: 1.4, cachedInput: 0.26, output: 4.4 }],
        ["accounts/fireworks/models/glm-5p3", { input: 1.4, cachedInput: 0.26, output: 4.4 }],
      ],
      inputModalitiesById: [
        ["accounts/fireworks/models/glm-5p4", ["text", "image"]],
        ["accounts/fireworks/models/glm-5p3", ["text"]],
      ],
      routerBaseModelById: [
        ["accounts/fireworks/routers/glm-latest", "accounts/fireworks/models/glm-5p3"],
      ],
      contextLengthById: [
        ["accounts/fireworks/models/glm-5p4", 1048576],
        ["accounts/fireworks/models/glm-5p3", 1048576],
      ],
      supportsToolsById: [],
    },
  };
}

async function setup({ withCatalog = true, withKey = true } = {}) {
  const root = await mkdtemp(path.join(os.tmpdir(), "nexus-omp-test-"));
  const home = path.join(root, "home");
  const nexusDir = path.join(root, "nexus", "setup-cli");
  await mkdir(path.join(nexusDir, "bin"), { recursive: true });
  await writeFile(path.join(nexusDir, "package.json"), JSON.stringify({ name: "@nexus/cli", version: "9.9.9" }));
  if (withKey) {
    await writeFile(
      path.join(nexusDir, "bin", "nexus-key-export.mjs"),
      "process.stdout.write('fw_test_key\\n');\n",
    );
  }
  await mkdir(path.join(home, ".nexus"), { recursive: true });
  if (withCatalog) {
    await writeFile(path.join(home, ".nexus", "catalog-cache.json"), JSON.stringify(fixtureCatalog()));
  }
  return {
    root,
    home,
    nexusDir,
    ompDir: path.join(home, ".omp", "agent"),
    modelsPath: path.join(home, ".omp", "agent", "models.yml"),
    configPath: path.join(home, ".omp", "agent", "config.yml"),
    async readModels() {
      try {
        return parse(await readFile(this.modelsPath, "utf8"));
      } catch {
        return null;
      }
    },
    async readConfig() {
      try {
        return parse(await readFile(this.configPath, "utf8"));
      } catch {
        return null;
      }
    },
  };
}

test("on registers the Nexus catalog and disables fireworks by default", async () => {
  const env = await setup();
  try {
    const result = runCli(["on", "--default"], env);
    assert.equal(result.status, 0, result.stderr);

    const models = await env.readModels();
    const nexusModels = models.providers.nexus.models;
    assert.deepEqual(nexusModels.map((model) => model.id), ["auto", "glm-5p4", "glm-latest"]);
    assert.equal(models.providers.fireworks, undefined);
    assert.match(models.providers.nexus.apiKey, /nexus-key-export\.mjs/);
    assert.equal(models.providers.nexus.headers["X-Title"], "OMP");
    assert.equal(models.providers.nexus.headers["HTTP-Referer"], "nexus/v9.9.9");

    const glm54 = nexusModels.find((model) => model.id === "glm-5p4");
    assert.equal(glm54.name, "GLM-5.4");
    assert.equal(glm54.contextWindow, 1048576);
    assert.deepEqual(glm54.input, ["text", "image"]);
    assert.deepEqual(glm54.cost, { input: 1.4, output: 4.4, cacheRead: 0.26, cacheWrite: 0 });

    const latest = nexusModels.find((model) => model.id === "glm-latest");
    assert.equal(latest.name, "GLM 5.3 (Latest)");
    assert.equal(latest.contextWindow, 1048576);

    const config = await env.readConfig();
    assert.equal(config.modelRoles.default, "nexus/auto");

    const status = runCli(["status"], env);
    assert.equal(status.status, 0, status.stderr);
    assert.match(status.stdout, /providers\.nexus\s+: on \(3 models\)/);
    assert.match(status.stdout, /providers\.fireworks : off/);
  } finally {
    await rm(env.root, { recursive: true, force: true });
  }
});

test("--with-fireworks adds the fireworks provider and a plain on removes it again", async () => {
  const env = await setup();
  try {
    const withFireworks = runCli(["on", "--with-fireworks"], env);
    assert.equal(withFireworks.status, 0, withFireworks.stderr);
    let models = await env.readModels();
    assert.match(models.providers.fireworks.apiKey, /nexus-key-export\.mjs/);
    assert.equal(models.providers.fireworks.headers["X-Title"], "OMP");

    const withoutFireworks = runCli(["on"], env);
    assert.equal(withoutFireworks.status, 0, withoutFireworks.stderr);
    models = await env.readModels();
    assert.equal(models.providers.fireworks, undefined);
    assert.equal(models.providers.nexus.models.length, 3);
  } finally {
    await rm(env.root, { recursive: true, force: true });
  }
});

test("off removes managed providers and restores the previous default model", async () => {
  const env = await setup();
  try {
    await mkdir(env.ompDir, { recursive: true });
    await writeFile(env.modelsPath, [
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
    ].join("\n"));
    await writeFile(env.configPath, "modelRoles:\n  default: user/model\n  smol: other/smol\n");

    const on = runCli(["on", "--default"], env);
    assert.equal(on.status, 0, on.stderr);
    let models = await env.readModels();
    assert.ok(models.providers.nexus.models.some((model) => model.id === "my-custom-model"));
    assert.ok(models.providers.keepme);
    assert.equal((await env.readConfig()).modelRoles.smol, "other/smol");

    const off = runCli(["off"], env);
    assert.equal(off.status, 0, off.stderr);
    models = await env.readModels();
    assert.equal(models.providers.nexus, undefined);
    assert.deepEqual(models.providers.keepme, { apiKey: "keep" });
    const config = await env.readConfig();
    assert.equal(config.modelRoles.default, "user/model");
    assert.equal(config.modelRoles.smol, "other/smol");
  } finally {
    await rm(env.root, { recursive: true, force: true });
  }
});

test("missing catalog cache still wires auto and reports the note", async () => {
  const env = await setup({ withCatalog: false });
  try {
    const result = runCli(["on"], env);
    assert.equal(result.status, 0, result.stderr);
    assert.match(result.stdout, /catalog cache missing/);
    const models = await env.readModels();
    assert.deepEqual(models.providers.nexus.models.map((model) => model.id), ["auto"]);
  } finally {
    await rm(env.root, { recursive: true, force: true });
  }
});

test("missing Nexus key export script fails without writing config", async () => {
  const env = await setup({ withKey: false });
  try {
    const result = runCli(["on"], env);
    assert.equal(result.status, 1);
    assert.match(result.stderr, /Nexus key export script not found/);
    assert.equal(await env.readModels(), null);
  } finally {
    await rm(env.root, { recursive: true, force: true });
  }
});

test("--version prints the package version", () => {
  const result = spawnSync(process.execPath, [BIN, "--version"], { encoding: "utf8" });
  assert.equal(result.status, 0, result.stderr);
  assert.equal(result.stdout.trim(), "0.1.1");
});
