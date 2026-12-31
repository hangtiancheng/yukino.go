import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import {
  copyFileSync,
  mkdirSync,
  mkdtempSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { test, type TestContext } from "node:test";
import { nextRelease, parseArgs } from "./tag.ts";

const dir = "libs/yukino_http";

test("requires exactly one module path and accepts only the preview option", () => {
  for (const args of [
    [],
    ["--dry-run"],
    ["../libs/foo"],
    ["/libs/foo"],
    ["libs/*"],
    ["--http=v1.2.3"],
    [dir, "libs/foo"],
    [dir, "--dry-run", "--dry-run"],
    [dir, "--local"],
    [dir, "--dry-run", "--local", "--local"],
    ["libs/../libs/yukino_http"],
    ["libs//yukino_http"],
    [dir, "--force"],
  ]) {
    assert.throws(() => parseArgs(args), /Usage:/);
  }
  assert.deepEqual(parseArgs(["--dry-run", "apps/task_flow/server"]), {
    moduleDir: "apps/task_flow/server",
    dryRun: true,
    localOnly: false,
  });
  assert.deepEqual(
    parseArgs(["--", "./libs/yukino_http/", "--dry-run", "--local"]),
    {
      moduleDir: dir,
      dryRun: true,
      localOnly: true,
    },
  );
});

test("orders stable versions numerically within one module", () => {
  const noise = [
    "v99.0.0",
    dir + "2/v99.0.0",
    dir + "/sub/v99.0.0",
    dir + "/v99.0.0-rc.1",
    dir + "/v99.0.0+build",
    dir + "/v099.0.0",
  ];
  assert.deepEqual(nextRelease(dir, noise), {
    latest: undefined,
    tag: dir + "/v0.0.1",
  });
  const releases = ["9.99.99", "10.9.99", "10.10.9", "10.10.10"].map(
    (v) => dir + "/v" + v,
  );
  for (const tags of [releases, [...releases].reverse()]) {
    assert.deepEqual(nextRelease(dir, [...tags, ...noise]), {
      latest: dir + "/v10.10.10",
      tag: dir + "/v10.10.11",
    });
  }
  assert.equal(
    nextRelease(dir, [dir + "/v0.0.9007199254740993"]).tag,
    dir + "/v0.0.9007199254740994",
  );
});

function fixture(t: TestContext) {
  const base = mkdtempSync(path.join(tmpdir(), "module-tag-"));
  t.after(() => rmSync(base, { recursive: true, force: true }));
  const repo = path.join(base, "work");
  const remote = path.join(base, "remote.git");
  const env = {
    ...Object.fromEntries(
      Object.entries(process.env).filter(([k]) => !k.startsWith("GIT_")),
    ),
    GIT_CONFIG_NOSYSTEM: "1",
    GIT_CONFIG_GLOBAL: path.join(base, "empty"),
    GIT_AUTHOR_NAME: "Test",
    GIT_AUTHOR_EMAIL: "test@example.org",
    GIT_COMMITTER_NAME: "Test",
    GIT_COMMITTER_EMAIL: "test@example.org",
  };
  mkdirSync(path.join(repo, dir), { recursive: true });
  mkdirSync(path.join(repo, "scripts"));
  for (const file of ["tag.ts", "go-deps.ts"])
    copyFileSync(
      new URL(file, import.meta.url),
      path.join(repo, "scripts", file),
    );
  writeFileSync(
    path.join(repo, "package.json"),
    '{"type":"module","version":"99.99.99"}',
  );
  writeFileSync(
    path.join(repo, "go.work"),
    "go 1.26.0\nuse (\n ./libs/yukino_http\n)\n",
  );
  const mod = path.join(repo, dir, "go.mod");
  writeFileSync(mod, "module github.com/hangtiancheng/yukino.go/" + dir + "\n");
  const git = (...args: string[]) =>
    execFileSync("git", args, {
      cwd: repo,
      env,
      encoding: "utf8",
      stdio: ["ignore", "pipe", "pipe"],
    }).trim();
  git("init", "-q");
  git("init", "--bare", "-q", remote);
  git("remote", "add", "origin", remote);
  git("add", ".");
  git("commit", "-qm", "initial");
  const run = (...args: string[]) =>
    spawnSync(process.execPath, [path.join(repo, "scripts/tag.ts"), ...args], {
      cwd: base,
      env,
      encoding: "utf8",
      timeout: 10000,
    });
  const tags = () => git("-C", remote, "tag", "--list");
  return { repo, remote, mod, git, run, tags };
}

test("allows an explicit offline preview but never publishes without origin", (t) => {
  const { git, run, tags } = fixture(t);
  git("remote", "remove", "origin");
  git("tag", dir + "/v0.0.3");
  const preview = run(dir, "--dry-run", "--local");
  assert.equal(preview.status, 0, preview.stderr);
  assert.match(preview.stdout, /Local preview only/);
  assert.ok(preview.stdout.includes("Next: " + dir + "/v0.0.4"));
  for (const args of [[dir], [dir, "--dry-run"], [dir, "--local"]]) {
    const attempt = run(...args);
    assert.equal(attempt.status, 1, attempt.stdout);
    assert.match(attempt.stderr, /--dry-run/);
  }
  assert.equal(git("tag"), dir + "/v0.0.3");
  assert.equal(tags(), "");
});

test("starts at v0.0.1 and increments only the selected module on subsequent runs", (t) => {
  const { git, run, tags } = fixture(t);
  git("tag", "libs/yukino_rpc/v10.0.0");
  git("tag", dir + "/v1.0.0-rc.1");
  for (const patch of [1, 2]) {
    const result = run(dir);
    assert.equal(result.status, 0, result.stderr);
    assert.ok(result.stdout.includes("Published: " + dir + "/v0.0." + patch));
  }
  assert.equal(tags(), dir + "/v0.0.1\n" + dir + "/v0.0.2");
});

test("rejects multiple push destinations before publishing", (t) => {
  const { git, remote, run, tags } = fixture(t);
  git("remote", "set-url", "--push", "origin", remote);
  git("remote", "set-url", "--add", "--push", "origin", remote + ".second");
  const result = run(dir);
  assert.equal(result.status, 1);
  assert.match(result.stderr, /one push URL/);
  assert.equal(tags(), "");
});

test("previews and publishes just the next remote tag at HEAD", (t) => {
  const { git, run, tags, remote } = fixture(t);
  const old = dir + "/v0.1.10";
  const next = dir + "/v0.1.11";
  git("tag", "-a", old, "-m", "annotated");
  git("push", "origin", "refs/tags/" + old);
  git("tag", "-d", old);
  git("tag", dir + "/v0.1.9");
  git("tag", "-a", "other/v8.0.0", "-m", "unrelated");
  git("config", "push.followTags", "true");
  const local = git("tag");
  const preview = run(dir, "--dry-run");
  assert.equal(preview.status, 0, preview.stderr);
  assert.ok(preview.stdout.includes("Next: " + next));
  assert.equal(tags(), old);
  assert.equal(git("tag"), local);
  const publish = run(dir);
  assert.equal(publish.status, 0, publish.stderr);
  assert.equal(tags(), old + "\n" + next);
  assert.equal(
    git("-C", remote, "rev-parse", "refs/tags/" + next),
    git("rev-parse", "HEAD"),
  );
  assert.equal(git("tag"), local);
});

test("uses higher local versions and reads the actual push destination", (t) => {
  const { git, remote, run, tags } = fixture(t);
  git("remote", "set-url", "origin", remote + ".missing");
  git("remote", "set-url", "--push", "origin", remote);
  git("tag", dir + "/v1.2.3");
  const result = run(dir);
  assert.equal(result.status, 0, result.stderr);
  assert.equal(tags(), dir + "/v1.2.4");
});

test("fails closed for invalid inputs, metadata and missing or unreachable origin", (t) => {
  const { run, git, mod, tags, remote } = fixture(t);
  const reject = (pattern: RegExp, ...args: string[]) => {
    const result = run(...args);
    assert.equal(result.status, 1, result.stdout);
    assert.match(result.stderr, pattern);
    assert.equal(tags(), "");
  };
  reject(/required/);
  reject(/Unknown workspace module/, "libs/unknown");
  writeFileSync(mod, "module example.org/wrong\n");
  reject(/does not match/, dir);
  writeFileSync(mod, "module example.org/" + dir + "\n");
  reject(/Commit changes/, dir);
  rmSync(mod);
  reject(/go\.mod/, dir);
  git("restore", ".");
  git("remote", "set-url", "origin", remote + ".missing");
  reject(/ls-remote failed/, dir);
  git("remote", "remove", "origin");
  reject(/remote failed/, dir);
});

test("reports rejected pushes without creating local tags", (t) => {
  const { remote, run, git, tags } = fixture(t);
  writeFileSync(path.join(remote, "hooks/pre-receive"), "#!/bin/sh\nexit 1\n", {
    mode: 0o755,
  });
  const result = run(dir);
  assert.equal(result.status, 1);
  assert.match(result.stderr, /push failed/);
  assert.equal(git("tag"), "");
  assert.equal(tags(), "");
});

test("does not overwrite a tag created during publication", (t) => {
  const { repo, remote, run, git, tags } = fixture(t);
  git("push", "origin", "HEAD:refs/heads/main");
  const original = git("rev-parse", "HEAD");
  git("commit", "--allow-empty", "-qm", "newer");
  writeFileSync(
    path.join(repo, ".git/hooks/pre-push"),
    '#!/bin/sh\nunset GIT_DIR GIT_WORK_TREE\ngit -C "$2" tag libs/yukino_http/v0.0.1 refs/heads/main\n',
    { mode: 0o755 },
  );
  const result = run(dir);
  assert.equal(result.status, 1, result.stdout);
  assert.match(result.stderr, /push failed/);
  assert.equal(tags(), dir + "/v0.0.1");
  assert.equal(git("-C", remote, "rev-parse", "refs/tags/" + tags()), original);
});
