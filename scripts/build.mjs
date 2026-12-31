import { createHash } from "node:crypto";
import { chmod, copyFile, mkdir, readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";
import { build } from "esbuild";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const distDir = path.join(root, "dist");
const outfile = path.join(distDir, "nexus-omp.mjs");

await mkdir(distDir, { recursive: true });
await build({
  entryPoints: [path.join(root, "bin", "nexus-omp.mjs")],
  outfile,
  bundle: true,
  platform: "node",
  format: "esm",
  target: "node22",
  minify: true,
  legalComments: "none",
  logLevel: "info",
  banner: {
    js: "import { createRequire as __nexusCreateRequire } from 'node:module'; const require = __nexusCreateRequire(import.meta.url);",
  },
});

const content = await readFile(outfile);
const hash = createHash("sha256").update(content).digest("hex");
await writeFile(`${outfile}.sha256`, `${hash}  nexus-omp.mjs\n`);
await copyFile(path.join(root, "install.sh"), path.join(distDir, "install.sh"));
await copyFile(path.join(root, "install.ps1"), path.join(distDir, "install.ps1"));
await chmod(outfile, 0o755).catch(() => {});
await chmod(path.join(distDir, "install.sh"), 0o755).catch(() => {});

process.stdout.write(`built dist/nexus-omp.mjs (${content.length} bytes, sha256 ${hash})\n`);
