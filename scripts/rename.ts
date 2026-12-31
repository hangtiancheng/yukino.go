import fs from "node:fs";
import path from "node:path";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const FALLBACK_IGNORED_DIRS = new Set([
  ".git",
  ".hg",
  ".svn",
  "node_modules",
  "env",
  "dist",
  "build",
  ".next",
  ".turbo",
  ".cache",
]);

type RenameRule = [source: string, target: string];
type CompiledRule = [pattern: RegExp, target: string];

interface RenamePlan {
  src: string;
  dst: string;
}

interface RenameOptions {
  root?: string;
  dryRun?: boolean;
  regex?: boolean;
  respectGitignore?: boolean;
}

interface CliArgs {
  rules: RenameRule[];
  root: string;
  apply: boolean;
  regex: boolean;
  noGitignore: boolean;
}

function applyLiteral(name: string, rules: RenameRule[]): string {
  let newName = name;
  for (const [source, target] of rules) {
    if (!source) continue;
    newName = newName.replaceAll(source, () => target);
  }
  return newName;
}

function applyRegex(name: string, compiled: CompiledRule[]): string {
  let newName = name;
  for (const [pattern, target] of compiled) {
    newName = newName.replace(pattern, target);
  }
  return newName;
}

function isGitRepo(root: string): boolean {
  const result = spawnSync(
    "git",
    ["-C", root, "rev-parse", "--is-inside-work-tree"],
    {
      stdio: ["pipe", "pipe", "pipe"],
    },
  );
  return (
    result.status === 0 &&
    (result.stdout ?? Buffer.alloc(0)).toString().trim() === "true"
  );
}

function gitIgnored(root: string, candidates: string[]): Set<string> {
  if (candidates.length === 0) return new Set<string>();

  const stdin = candidates.join("\x00");
  const result = spawnSync(
    "git",
    ["-C", root, "check-ignore", "--stdin", "-z"],
    {
      input: stdin,
      stdio: ["pipe", "pipe", "pipe"],
    },
  );

  if (result.status !== 0 && result.status !== 1) {
    throw (
      result.error ??
      new Error(result.stderr.toString() || "git check-ignore failed")
    );
  }
  const output = (result.stdout ?? Buffer.alloc(0)).toString();
  const ignored = new Set(output.split("\x00").filter(Boolean));
  return ignored;
}

function collectPaths(root: string, respectGitignore: boolean): string[] {
  const useGit = respectGitignore && isGitRepo(root);
  const paths: string[] = [];
  function walk(dir: string): void {
    const entries = fs
      .readdirSync(dir, { withFileTypes: true })
      .filter(
        (entry) =>
          entry.name !== ".git" &&
          (useGit || !FALLBACK_IGNORED_DIRS.has(entry.name)),
      );
    const ignored = useGit
      ? gitIgnored(
          root,
          entries.map((entry) => path.join(dir, entry.name)),
        )
      : new Set<string>();
    for (const entry of entries) {
      const file = path.join(dir, entry.name);
      if (ignored.has(file)) continue;
      if (entry.isDirectory()) walk(file);
      paths.push(file);
    }
  }
  walk(root);
  return paths;
}

function buildPlans(
  paths: string[],
  rules: RenameRule[],
  regex: boolean,
): RenamePlan[] {
  const compiled: CompiledRule[] = regex
    ? rules.map(([src, dst]): CompiledRule => [new RegExp(src), dst])
    : [];

  const plans: RenamePlan[] = [];
  for (const src of paths) {
    const baseName = path.basename(src);
    const newName = regex
      ? applyRegex(baseName, compiled)
      : applyLiteral(baseName, rules);
    if (newName === baseName) continue;
    if (
      !newName ||
      newName === "." ||
      newName === ".." ||
      newName === ".git" ||
      /[\\/\0]/.test(newName)
    ) {
      throw new Error(`invalid destination name: ${newName}`);
    }
    plans.push({ src, dst: path.join(path.dirname(src), newName) });
  }
  const destinations = new Set<string>();
  for (const { dst } of plans) {
    if (destinations.has(dst)) throw new Error(`duplicate destination: ${dst}`);
    destinations.add(dst);
  }
  return plans;
}

function execute(
  plans: RenamePlan[],
  dryRun: boolean,
): [renamed: number, skipped: number] {
  let succeeded = 0;
  let skipped = 0;
  for (const plan of plans) {
    if (fs.lstatSync(plan.dst, { throwIfNoEntry: false })) {
      console.error(`[SKIP] target exists: ${plan.src} -> ${plan.dst}`);
      skipped++;
      continue;
    }
    console.log(`[${dryRun ? "DRY" : "OK "}] ${plan.src} -> ${plan.dst}`);
    if (!dryRun) fs.renameSync(plan.src, plan.dst);
    succeeded++;
  }
  return [succeeded, skipped];
}

function renamePaths(
  rules: RenameRule[],
  options: RenameOptions = {},
): [renamed: number, skipped: number] {
  const rootPath = path.resolve(options.root ?? ".");
  if (!fs.existsSync(rootPath) || !fs.statSync(rootPath).isDirectory()) {
    throw new Error(`root is not a directory: ${rootPath}`);
  }

  const paths = collectPaths(rootPath, options.respectGitignore ?? true);
  const plans = buildPlans(paths, rules, options.regex ?? false);
  return execute(plans, options.dryRun ?? true);
}

function parseCliRules(raw: string[]): RenameRule[] {
  const rules: RenameRule[] = [];
  for (const item of raw) {
    if (!item.includes("=>")) {
      throw new Error(`invalid rule (expected SOURCE=>TARGET): '${item}'`);
    }
    const idx = item.indexOf("=>");
    if (!idx) throw new Error("empty source");
    const source = item.slice(0, idx);
    const target = item.slice(idx + 2);
    rules.push([source, target]);
  }
  return rules;
}

function parseCliArgs(argv: string[]): CliArgs {
  const args = argv.slice(2);
  const ruleArgs: string[] = [];
  const result: CliArgs = {
    rules: [],
    root: ".",
    apply: false,
    regex: false,
    noGitignore: false,
  };

  for (let i = 0; i < args.length; i++) {
    if (args[i] === "--root") {
      if (!args[i + 1] || args[i + 1].startsWith("--"))
        throw new Error("--root requires a directory");
      result.root = args[++i];
    } else if (args[i] === "--apply") {
      result.apply = true;
    } else if (args[i] === "--regex") {
      result.regex = true;
    } else if (args[i] === "--no-gitignore") {
      result.noGitignore = true;
    } else if (!args[i].startsWith("--")) {
      ruleArgs.push(args[i]);
    } else {
      throw new Error(`unknown option: ${args[i]}`);
    }
  }

  result.rules = parseCliRules(ruleArgs);
  return result;
}

function main(argv: string[]): number {
  const cli = parseCliArgs(argv);
  if (cli.rules.length === 0) {
    console.log(
      'Usage: node scripts/rename.ts "SOURCE=>TARGET" [...] [options]\n\n' +
        "Options:\n" +
        "  --root <dir>      Directory to scan (default: .)\n" +
        "  --apply           Actually rename (default: dry-run)\n" +
        "  --regex           Treat rules as regex substitutions\n" +
        "  --no-gitignore    Do not skip git-ignored paths\n\n" +
        "Examples:\n" +
        '  node scripts/rename.ts "foo=>bar" --apply\n' +
        '  node scripts/rename.ts "old_name=>new_name" --root ./src --apply',
    );
    return 1;
  }
  const [renamed, skipped] = renamePaths(cli.rules, {
    root: cli.root,
    dryRun: !cli.apply,
    regex: cli.regex,
    respectGitignore: !cli.noGitignore,
  });
  console.log(
    `\nDone. renamed=${renamed}, skipped=${skipped}, dry_run=${!cli.apply}`,
  );
  return skipped ? 1 : 0;
}

if (
  process.argv[1] &&
  fileURLToPath(import.meta.url) === path.resolve(process.argv[1])
) {
  process.exit(main(process.argv));
}

export {
  applyLiteral,
  applyRegex,
  isGitRepo,
  gitIgnored,
  collectPaths,
  buildPlans,
  execute,
  renamePaths,
  parseCliRules,
  parseCliArgs,
  main,
};
export type { RenameRule, CompiledRule, RenamePlan, RenameOptions, CliArgs };
