// What the repository tracks, ignores and serves.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, readFileSync, readdirSync } from "node:fs";
import path from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { parse } from "yaml";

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

test("no image build gets the deployment secrets", () => {
  const secrets = ["secrets/key", ".env", "dashboard.env", "backup.env", "prod-image.env", "dashboard.env.bak", ".dashboard.env.tmp-1", "..env.tmp-1", "backup-sink/.dev.vars"];
  const examples = [".env.example", "backup.env.example", "dashboard.env.example"];
  const pattern = (line) => new RegExp(`^${line.replace(/^!/, "").replaceAll(".", "\\.").replace(/\*\*\/|\*/g, (m) => (m === "*" ? "[^/]*" : "(.*/)?"))}(/|$)`);
  for (const dockerfile of ["server/Dockerfile", "docker/dev.Dockerfile"]) {
    const lines = read(`${dockerfile}.dockerignore`).split(/\r?\n/).filter((line) => line && !line.startsWith("#"));
    // As in BuildKit, the last line that matches decides.
    const sent = (name) => lines.findLast((line) => pattern(line).test(`server/deploy/${name}`))?.startsWith("!") ?? true;
    assert.deepEqual([...secrets, ...examples].filter(sent), examples, dockerfile);
  }
});

test("git ignores every env file but the examples, and no tracked file is ignored", { skip }, () => {
  const env = [".env", ".env.local", "web/.env.development", "server/deploy/.env.bak", "server/deploy/dashboard.env", "server/deploy/dashboard.env.bak"];
  const examples = ["server/deploy/.env.example", "server/deploy/dashboard.env.example"];
  assert.deepEqual(git("check-ignore", "--no-index", "--", ...env, ...examples), env);
  assert.deepEqual(git("ls-files", "-ci", "--exclude-standard"), []);
});

test("the bug form offers every page in the sidebar, by its current name", () => {
  const pages = [...read("web/src/layouts/AppLayout.astro").matchAll(/\{ key: '\w+', label: '([^']+)', href:/g)].map(([, label]) => label);
  const area = parse(read(".github/ISSUE_TEMPLATE/bug_report.yml")).body.find((field) => field.id === "area").attributes.options;
  assert.ok(pages.length);
  assert.deepEqual(area.slice(0, pages.length), pages);
});
