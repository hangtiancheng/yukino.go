import { spawnSync } from "node:child_process";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { parseGoMod, parseGoWork } from "./go-deps.ts";

const ROOT_DIR = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  "..",
);
const USAGE = [
  "Usage: pnpm run tag <module-path> [--dry-run [--local]]",
  "Example: pnpm run tag libs/yukino_http --dry-run",
  "Use --dry-run --local to preview local tags without contacting origin.",
].join("\n");
const VERSION = /^v(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)$/;

export function isValidVersion(version: string): boolean {
  return VERSION.test(version);
}

export function parseArgs(args: string[]) {
  let dryRun = false;
  let localOnly = false;
  let moduleDir: string | undefined;
  // Some package managers pass their argument separator through to Node.
  for (const arg of args[0] === "--" ? args.slice(1) : args) {
    if (arg === "--dry-run" && !dryRun) {
      dryRun = true;
    } else if (arg === "--local" && !localOnly) {
      localOnly = true;
    } else if (
      moduleDir === undefined &&
      /^(?:\.\/)?(?:[\w-]+\/)+[\w-]+\/?$/.test(arg)
    ) {
      moduleDir = arg.replace(/^\.\//, "").replace(/\/$/, "");
    } else {
      throw new Error(`Unexpected argument ${JSON.stringify(arg)}.\n${USAGE}`);
    }
  }
  if (!moduleDir) throw new Error(`A module path is required.\n${USAGE}`);
  if (localOnly && !dryRun) {
    throw new Error(`--local requires --dry-run.\n${USAGE}`);
  }
  return { moduleDir, dryRun, localOnly };
}

// Only direct, stable releases of this exact module contribute to its version.
export function nextRelease(moduleDir: string, tags: Iterable<string>) {
  const prefix = moduleDir + "/";
  let latest: string | undefined;
  let major = 0n,
    minor = 0n,
    patch = 0n;
  for (const tag of tags) {
    if (!tag.startsWith(prefix)) continue;
    const version = tag.slice(prefix.length);
    if (!isValidVersion(version)) continue;
    const [x, y, z] = version.slice(1).split(".").map(BigInt);
    if (
      latest &&
      (x < major || (x === major && (y < minor || (y === minor && z <= patch))))
    )
      continue;
    latest = tag;
    [major, minor, patch] = [x, y, z];
  }
  return { latest, tag: `${prefix}v${major}.${minor}.${patch + 1n}` };
}

function git(args: string[]): string {
  const result = spawnSync("git", args, {
    cwd: ROOT_DIR,
    encoding: "utf8",
    env: { ...process.env, GIT_TERMINAL_PROMPT: "0" },
    timeout: 120_000,
    maxBuffer: 16 * 1024 * 1024,
  });
  if (result.error || result.status !== 0) {
    const reason =
      result.error?.message ||
      result.stderr?.trim() ||
      result.signal ||
      `exit ${result.status}`;
    const hint =
      args[0] === "push" ? " Check the remote tag before retrying." : "";
    // Git may include the configured remote URL in its diagnostics.
    const safeReason = reason.replace(
      /(https?:\/\/)[^\s/]+@/gi,
      "$1[redacted]@",
    );
    throw new Error(`git ${args[0]} failed: ${safeReason}${hint}`);
  }
  return result.stdout.trimEnd();
}

function releaseCommit(moduleDir: string): string {
  const dirs = parseGoWork(path.join(ROOT_DIR, "go.work")).map((dir) =>
    dir.replace(/^\.\//, ""),
  );
  if (!dirs.includes(moduleDir)) {
    throw new Error(
      `Unknown workspace module "${moduleDir}". Choose one of: ${dirs.join(", ")}`,
    );
  }
  const modFile = `${moduleDir}/go.mod`;
  const { modulePath } = parseGoMod(path.join(ROOT_DIR, modFile));
  if (!modulePath.endsWith("/" + moduleDir)) {
    throw new Error(
      `${modFile} declares "${modulePath}", which does not match "${moduleDir}".`,
    );
  }
  const commit = git(["rev-parse", "--verify", "HEAD^{commit}"]);
  // Do not release a module that only exists in the working tree.
  git(["ls-files", "--error-unmatch", "--", "go.work", modFile]);
  if (git(["diff", "--name-only", commit, "--", "go.work", modFile])) {
    throw new Error(`Commit changes to go.work and ${modFile} before tagging.`);
  }
  return commit;
}

function remoteTags(moduleDir: string): string[] {
  // A separate push URL can point at a different repository than the fetch URL.
  const urls = git(["remote", "get-url", "--push", "--all", "origin"]).split(
    "\n",
  );
  if (urls.length !== 1 || !urls[0])
    throw new Error("Expected one push URL for origin.");
  const prefix = "refs/tags/";
  const output = git([
    "ls-remote",
    "--refs",
    "--tags",
    "--",
    urls[0],
    `${prefix}${moduleDir}/v*`,
  ]);
  if (!output) return [];
  return output.split("\n").map((line) => {
    const [oid, ref] = line.split("\t");
    if (
      !/^[a-f0-9]{40}(?:[a-f0-9]{24})?$/.test(oid) ||
      !ref?.startsWith(prefix)
    ) {
      throw new Error("Unexpected tag listing from origin.");
    }
    return ref.slice(prefix.length);
  });
}

export function main(args: string[]) {
  if (args.length === 1 && ["-h", "--help"].includes(args[0])) {
    console.log(USAGE);
    return;
  }
  const { moduleDir, dryRun, localOnly } = parseArgs(args);
  const commit = releaseCommit(moduleDir);
  const tags = git([
    "for-each-ref",
    "--format=%(refname:strip=2)",
    `refs/tags/${moduleDir}/v*`,
  ]).split("\n");
  if (localOnly) {
    console.log("Local preview only. The next version may differ on origin.");
  } else {
    try {
      for (const tag of remoteTags(moduleDir)) tags.push(tag);
    } catch (error) {
      const reason = error instanceof Error ? error.message : String(error);
      throw new Error(
        `${reason}\nNo tag was published. For a local preview, run pnpm run tag ${moduleDir} --dry-run --local`,
      );
    }
  }
  const { latest, tag } = nextRelease(moduleDir, tags);
  console.log(`Latest: ${latest ?? "none"}\nNext: ${tag}\nCommit: ${commit}`);
  if (dryRun) {
    console.log("Dry run. No tags were created or pushed.");
    return;
  }

  // Push the exact commit we checked. Never overwrite a tag or push other tags.
  const ref = `refs/tags/${tag}`;
  const result = git([
    "push",
    "--porcelain",
    "--no-follow-tags",
    "origin",
    `${commit}:${ref}`,
  ]);
  if (
    !result
      .split("\n")
      .some((line) => line.startsWith("*\t") && line.includes(`:${ref}\t`))
  ) {
    throw new Error(
      `Could not confirm creation of ${tag}. Check origin before retrying.`,
    );
  }
  console.log(`Published: ${tag}`);
}

if (
  process.argv[1] &&
  fileURLToPath(import.meta.url) === path.resolve(process.argv[1])
) {
  try {
    main(process.argv.slice(2));
  } catch (error) {
    console.error(error instanceof Error ? error.message : String(error));
    process.exitCode = 1;
  }
}
