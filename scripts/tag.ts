import fs from "node:fs";
import { spawnSync } from "node:child_process";
import path from "node:path";
import { fileURLToPath } from "node:url";

const ROOT_DIR = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

const MODULES = {
  cache: "libs/yukino_cache",
  http: "libs/yukino_http",
  log: "libs/yukino_log",
  orm: "libs/yukino_orm",
  rpc: "libs/yukino_rpc",
  skiplist: "libs/yukino_skiplist",
};

type ModuleKey = keyof typeof MODULES;
type ModuleVersions = Partial<Record<ModuleKey, string>>;

function isModuleKey(key: string): key is ModuleKey {
  return key in MODULES;
}

function run(command: string[]): void {
  console.log(`> ${command.join(" ")}`);
  const result = spawnSync(command[0], command.slice(1), { stdio: "inherit" });
  if (result.status !== 0) {
    throw new Error(
      `Command failed: ${command.join(" ")} (exit ${result.status ?? "?"})`,
    );
  }
}

function normalizeVersion(ver: string): string {
  return ver.startsWith("v") ? ver : `v${ver}`;
}

function isValidVersion(ver: string): boolean {
  return /^v\d+\.\d+\.\d+/.test(ver);
}

function readPackageVersion(): string {
  const pkgPath = path.join(ROOT_DIR, "package.json");
  const pkg: { version?: unknown } = JSON.parse(
    fs.readFileSync(pkgPath, "utf-8"),
  );
  const ver = pkg.version;
  if (typeof ver !== "string" || ver.length === 0) {
    throw new Error("package.json does not contain a version field");
  }
  return normalizeVersion(ver);
}

function main(versions?: ModuleVersions): void {
  let resolved: ModuleVersions;

  if (!versions || Object.keys(versions).length === 0) {
    const ver = readPackageVersion();
    console.log(`No modules specified, using package.json version: ${ver}\n`);
    resolved = Object.fromEntries(
      Object.keys(MODULES).map((k): [string, string] => [k, ver]),
    );
  } else {
    resolved = versions;
  }

  const tagged: string[] = [];

  for (const [key, mod] of Object.entries(MODULES)) {
    if (!isModuleKey(key)) continue;
    const raw = resolved[key];
    if (!raw) continue;
    const ver = normalizeVersion(raw);
    if (!isValidVersion(ver)) {
      throw new Error(
        `invalid version for ${key}: "${raw}" (expected [v]X.Y.Z)`,
      );
    }
    const tag = `${mod}/${ver}`;
    run(["git", "tag", tag]);
    run(["git", "push", "origin", tag]);
    tagged.push(tag);
  }

  if (tagged.length === 0) {
    console.log("No modules specified.");
  } else {
    console.log(`\nTagged and pushed: ${tagged.join(", ")}`);
  }
}

function parseArgs(argv: string[]): ModuleVersions {
  const args = argv.slice(2);
  if (args.length === 0) {
    return {};
  }

  const versions: ModuleVersions = {};
  for (const arg of args) {
    const m = arg.match(/^--(\w+)=(.+)$/);
    if (!m) {
      console.error(`invalid argument: ${arg}`);
      process.exit(1);
    }
    const [, key, ver] = m;
    if (!isModuleKey(key)) {
      console.error(
        `unknown module: ${key} (expected: ${Object.keys(MODULES).join(", ")})`,
      );
      process.exit(1);
    }
    versions[key] = ver;
  }
  return versions;
}

if (
  process.argv[1] &&
  fileURLToPath(import.meta.url) === path.resolve(process.argv[1])
) {
  main(parseArgs(process.argv));
}

export {
  main,
  parseArgs,
  normalizeVersion,
  isValidVersion,
  readPackageVersion,
  MODULES,
};
export type { ModuleKey, ModuleVersions };
