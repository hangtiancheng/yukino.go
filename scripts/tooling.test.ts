import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { collectModules } from "./go-deps.ts";
import { renamePaths, parseCliArgs, applyLiteral } from "./rename.ts";
import { isValidVersion } from "./tag.ts";

test("the dependency report includes every workspace module", () => {
  const dirs = collectModules(process.cwd())
    .map((m) => m.modulePath)
    .sort();
  const expected = execFileSync("go", ["list", "-m"], { encoding: "utf8" });
  assert.deepEqual(dirs, expected.trim().split("\n").sort());
});

test("release versions require a complete numeric triple", () => {
  assert.ok(isValidVersion("v0.0.3"));
  for (const invalid of ["v01.0.0", "v1.0.0/extra", "v1.0", "v1.0.1.2"]) {
    assert.ok(!isValidVersion(invalid));
  }
});

test("rename plans stay in the parent directory and respect Git ignores", (t) => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "rename-"));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  execFileSync("git", ["init", "-q", root]);
  fs.writeFileSync(path.join(root, ".gitignore"), "ignored/\n");
  fs.mkdirSync(path.join(root, "ignored"));
  fs.mkdirSync(path.join(root, "old"));
  for (const dir of ["ignored", "old"])
    fs.writeFileSync(path.join(root, dir, "old"), "data");
  assert.throws(() =>
    renamePaths([["old", "../outside"]], { root, dryRun: false }),
  );
  assert.throws(() => parseCliArgs(["node", "rename.ts", "--root"]));
  assert.equal(applyLiteral("abc", [["b", "$&"]]), "a$&c");
  assert.deepEqual(renamePaths([["old", "new"]], { root }), [2, 0]);
  assert.deepEqual(
    renamePaths([["old", "new"]], { root, dryRun: false }),
    [2, 0],
  );
  assert.ok(fs.existsSync(path.join(root, "ignored", "old")));
  assert.ok(fs.existsSync(path.join(root, "new", "new")));
});

test("workspace guides and local Markdown links resolve", () => {
  for (const { dir } of collectModules(process.cwd())) {
    const guide = dir === "apps/task_flow/server" ? path.dirname(dir) : dir;
    assert.ok(fs.existsSync(path.join(guide, "README.md")), dir);
  }
  const files = execFileSync("git", ["ls-files", "-z", "*.md"], {
    encoding: "utf8",
  });
  for (const file of files.split("\0").filter(Boolean)) {
    const source = fs.readFileSync(file, "utf8");
    for (const [, href] of source.matchAll(/\]\(([^)\s]+)\)/g)) {
      if (/^[a-z]+:/i.test(href)) continue;
      const [relative, anchor] = decodeURIComponent(href).split("#");
      const target = relative
        ? path.resolve(path.dirname(file), relative)
        : file;
      assert.ok(fs.existsSync(target), `${file} links to ${href}`);
      if (!anchor || !target.endsWith(".md")) continue;
      const headings = fs
        .readFileSync(target, "utf8")
        .matchAll(/^#{1,6} (.+)$/gm);
      const slugs = Array.from(headings, ([, title]) =>
        title
          .toLowerCase()
          .replace(/[^\p{L}\p{N} _-]/gu, "")
          .replaceAll(" ", "-"),
      );
      assert.ok(
        slugs.includes(anchor),
        `${file} links to missing heading ${href}`,
      );
    }
  }
});

test("Task Flow Dockerfiles resolve local copies from the workspace context", () => {
  for (const app of ["client", "server"]) {
    const source = fs.readFileSync(`apps/task_flow/${app}/Dockerfile`, "utf8");
    for (const [, args] of source.matchAll(/^COPY (.+)$/gm)) {
      if (args.startsWith("--from=")) continue;
      for (const input of args.split(/\s+/).slice(0, -1)) {
        assert.ok(fs.existsSync(input), `${app} build is missing ${input}`);
      }
    }
  }
});

test("root package scripts resolve to Makefile targets", () => {
  const pkg = JSON.parse(fs.readFileSync("package.json", "utf8"));
  const targets = new Set<string>();
  for (const script of Object.values<string>(pkg.scripts)) {
    if (script.startsWith("make ")) targets.add(script.split(" ")[1]);
  }
  assert.ok(targets.has("test") && targets.has("build"));
  execFileSync("make", ["--dry-run", ...targets], { stdio: "pipe" });
});
