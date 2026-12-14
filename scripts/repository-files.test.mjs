// What the repository tracks, ignores and serves.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, readFileSync, readdirSync } from "node:fs";
import path from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const read = (file) => readFileSync(path.join(root, file), "utf8");
const git = (...args) => execFileSync("git", args, { cwd: root, encoding: "utf8" }).split("\n").filter(Boolean);
// A release package has no git files. In CI a missing checkout is a failure, never a quiet skip.
const skip = !existsSync(path.join(root, ".git")) && !process.env.GITHUB_ACTIONS && "not a git checkout";

test("docs/evidence is not tracked, and it and the captures folder are ignored", { skip }, () => {
  assert.deepEqual(git("ls-files", "--", "docs/evidence"), [], "finished screenshots live at tag v1.1.1");
  const pictures = ["docs/evidence/new/page.png", "web/tmp/shots/new/page.png"];
  assert.deepEqual(git("check-ignore", "--no-index", "--", ...pictures), pictures);
});

test("browser tests take screenshots from one spec, with one switch", () => {
  const specs = readdirSync(path.join(root, "web/tests")).filter((name) => name.endsWith(".ts"));
  assert.deepEqual(specs.filter((name) => /shots.*\.spec\.ts$/.test(name)), ["shots.spec.ts"]);
  const readers = specs.filter((name) => /process\.env\.\w*(SHOT|EVIDENCE|FRAMES)/.test(read(`web/tests/${name}`)));
  assert.deepEqual(readers, ["shots.ts"], "use shotsDir");
});

test("every file in web/public is used by the app", { skip }, () => {
  // Fonts and link icons have their own checks, helloMedia.ts looks for media/, and browsers ask for /favicon.ico.
  const served = git("ls-files", "--", "web/public").filter((file) => !/^web\/public\/(fonts\/|link-icons\/|media\/|favicon\.ico$)/.test(file));
  const source = git("ls-files", "--", "web/src").map(read).join("\n");
  assert.deepEqual(served.filter((file) => !source.includes(file.slice("web/public".length))), []);
});
