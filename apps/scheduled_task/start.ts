#!/usr/bin/env node
import { spawnSync } from "node:child_process";
import { mkdirSync } from "node:fs";

if (!process.execve) {
  throw new Error("This launcher requires process.execve. Use Node.js 24+ on Unix.");
}

process.chdir(import.meta.dirname);
mkdirSync("bin", { recursive: true });

const binary = "./bin/scheduled_task";
const build = spawnSync("go", ["build", "-o", binary, "./cmd/scheduled_task"], {
  stdio: "inherit",
});
if (build.error) throw build.error;
if (build.status !== 0) process.exit(build.status ?? 1);

// Replace Node so the server receives shutdown signals directly.
process.execve(binary, [binary, ...process.argv.slice(2)], process.env);
