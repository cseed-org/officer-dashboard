// What the repository tracks, ignores and serves.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync } from "node:fs";
import path from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const git = (...args) => execFileSync("git", args, { cwd: root, encoding: "utf8" }).split("\n").filter(Boolean);
// A release package has no git files. In CI a missing checkout is a failure, never a quiet skip.
const skip = !existsSync(path.join(root, ".git")) && !process.env.GITHUB_ACTIONS && "not a git checkout";

test("docs/evidence is not tracked, and it and the captures folder are ignored", { skip }, () => {
  assert.deepEqual(git("ls-files", "--", "docs/evidence"), [], "finished screenshots live at tag v1.1.1");
  const pictures = ["docs/evidence/new/page.png", "web/tmp/shots/new/page.png"];
  assert.deepEqual(git("check-ignore", "--no-index", "--", ...pictures), pictures);
});
