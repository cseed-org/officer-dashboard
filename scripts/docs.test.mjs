import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, readFileSync, readdirSync } from "node:fs";
import { test } from "node:test";
import { extractEndpoints } from "../web/integrations/endpoints.mjs";

const read = (path) => readFileSync(new URL(`../${path}`, import.meta.url), "utf8");
const docsDir = new URL("../docs/", import.meta.url);
const guides = readdirSync(docsDir, { withFileTypes: true })
  .filter((entry) => entry.isFile() && entry.name.endsWith(".md"))
  .map((entry) => entry.name);
const docs = Object.fromEntries(guides.map((name) => [name, readFileSync(new URL(name, docsDir), "utf8")]));
const allDocs = Object.values(docs).join("\n");
const normalizeProse = (markdown) => markdown
  .replace(/\*\*|__/g, "")
  .replace(/\s+/g, " ")
  .trim();
const canonicalPath = (path) => path
  .replace(/\/:[A-Za-z][A-Za-z0-9_]*/g, "/:param")
  .replace(/\/\{[A-Za-z][A-Za-z0-9_]*\}/g, "/:param");
const documentedPath = (path) => {
  const normalized = canonicalPath(allDocs);
  if (normalized.includes(canonicalPath(path))) return true;
  // The Launchpad guide states the canonical prefix once, then uses short rows such
  // as `POST /cohorts/:id`. Accept that shorthand only when the prefix is present.
  const prefix = "/api/buildspace-launchpad";
  return path.startsWith(`${prefix}/`) && normalized.includes(prefix) && normalized.includes(canonicalPath(path.slice(prefix.length)));
};

test("every ENDPOINTS path is documented in a guide", () => {
  const endpoints = { ...extractEndpoints(read("src/core/contracts.ts")), ...extractEndpoints(read("src/core/dev-contracts.ts")) };
  const missing = Object.entries(endpoints)
    .filter(([, endpoint]) => !documentedPath(endpoint.path))
    .map(([name, endpoint]) => `${name}: ${endpoint.method} ${endpoint.path}`);
  assert.deepEqual(missing, [], "document each endpoint in docs/api.md or a feature guide");
});

test("API guide references live contract enforcement and implementation files", () => {
  const api = docs["api.md"];
  for (const path of [
    "src/core/contracts.ts",
    "web/src/lib/format.ts",
    "server/internal/api/dto.go",
    "server/internal/purchases/lifecycle.go",
    "scripts/contract-check.mjs",
    "scripts/gen-mcp-tools.mjs",
  ]) {
    assert.ok(existsSync(new URL(`../${path}`, import.meta.url)), `${path} should exist`);
  }
  for (const removed of ["tests/core/contracts.test.ts", "src/core/money.ts", "src/core/metrics.ts", "src/core/purchase-lifecycle.ts", "requireRole(locals"]) {
    assert.ok(!api.includes(removed), `docs/api.md still references removed ${removed}`);
  }
});

test("every path in the AGENTS.md files exists", () => {
  for (const guide of ["AGENTS.md", "server/AGENTS.md", "web/AGENTS.md"]) {
    const paths = [...read(guide).matchAll(/`(\.node-version|[\w.-]+\/[\w./-]*)`/g)].map((match) => match[1]);
    assert.ok(paths.length > 0, guide);
    assert.deepEqual(paths.filter((path) => !existsSync(new URL(`../${path}`, import.meta.url))), [], guide);
  }
});

test("architecture lists every internal package and current command set", () => {
  const architecture = docs["architecture.md"];
  const internalDir = new URL("../server/internal/", import.meta.url);
  const packages = readdirSync(internalDir, { withFileTypes: true }).filter((entry) => entry.isDirectory()).map((entry) => entry.name);
  assert.deepEqual(packages.filter((name) => !architecture.includes(`internal/${name}`)), []);
  const main = read("server/cmd/dashboard/main.go");
  const usage = /usage: dashboard \[([^\]]+)\]/.exec(main)?.[1];
  const documentedUsage = /cmd\/dashboard\s+main: ([^\n]+)/.exec(architecture)?.[1].replaceAll(" ", "").trim();
  assert.equal(documentedUsage, usage, "architecture command list should match main.go usage");
});

test("migration guidance uses the highest existing file without pinning the next number", () => {
  const contributing = normalizeProse(read("CONTRIBUTING.md"));
  assert.ok(contributing.includes("next zero-padded, numbered SQL file"));
  assert.ok(contributing.includes("after the highest existing file"));
  assert.ok(contributing.includes("illustrative example only"));
  assert.ok(docs["architecture.md"].includes("migrations 0000 onward"));
  assert.ok(!docs["architecture.md"].includes("0000–0010"));
});

test("documentation index links every top-level guide", () => {
  const index = docs["README.md"];
  const missing = guides.filter((name) => name !== "README.md" && !index.includes(`](${name})`));
  assert.deepEqual(missing, []);
});

// Files in the operations folders that are not operations scripts. Any other one must be linked in the
// tooling map. An entry that ends in "/" covers a folder.
const notOperations = [
  "scripts/buildspace-discord-stub.mjs", "scripts/check-doc-links.mjs", "scripts/contract-check.mjs", "scripts/contract-helpers.mjs",
  "scripts/contract-workspace.mjs", "scripts/dependabot-update-type.mjs", "scripts/fake-docker.mjs", "scripts/file-sizes.json",
  "scripts/gen-api-docs.mjs", "scripts/gen-mcp-tools.mjs", "scripts/mcp-sdk-e2e.mjs", "scripts/third-party-licenses.astro.mjs",
  "scripts/third-party-licenses.mjs", "scripts/third-party-licenses/",
  "server/deploy/.env.example", "server/deploy/.gitignore", "server/deploy/backup.env.example", "server/deploy/dashboard.env.example",
  // The backup Worker: the map links its folder.
  "server/deploy/backup-sink/migrations/", "server/deploy/backup-sink/package-lock.json", "server/deploy/backup-sink/package.json",
  "server/deploy/backup-sink/src/", "server/deploy/backup-sink/test/", "server/deploy/backup-sink/wrangler.toml",
];
const covers = (entry, file) => (entry.endsWith("/") ? file.startsWith(entry) : file === entry);
const isTest = (file) => /^scripts\/([^/]+\.test\.mjs|test_[^/]+\.py)$/.test(file);
const unlisted = (files, map) => files.filter((file) => !isTest(file) && !notOperations.some((entry) => covers(entry, file)) && !map.includes(`](../../${file})`));

// Git leaves out what a host or a build puts in these folders. A release package has no git files; CI must have them.
const noGit = !existsSync(new URL("../.git", import.meta.url)) && !process.env.GITHUB_ACTIONS && "not a git checkout";

test("the operations tooling map links every operations script", { skip: noGit }, () => {
  const files = execFileSync("git", ["ls-files", "--cached", "--others", "--exclude-standard", "--", "scripts", "server/scripts", "server/deploy"], {
    cwd: new URL("..", import.meta.url), encoding: "utf8",
  }).split("\n").filter((file) => file && existsSync(new URL(`../${file}`, import.meta.url)));
  for (const file of ["scripts/update", "server/scripts/backup", "server/deploy/backup.py", "server/deploy/backup-sink/src/index.ts"]) assert.ok(files.includes(file), file);
  const map = read("docs/deploy/tooling-map.md");
  assert.deepEqual(unlisted(files, map), [], "link it in docs/deploy/tooling-map.md, or add it to notOperations");
  assert.deepEqual(notOperations.filter((entry) => !files.some((file) => covers(entry, file))), [], "remove what is gone from notOperations");
  assert.ok(map.includes("](../../server/deploy/backup-sink)"));
  assert.ok(docs["README.md"].includes("](deploy/tooling-map.md)"));
});

test("an operations script is found in a subfolder and without an extension", () => {
  const missing = ["scripts/ops/recover.sh", "server/scripts/maintenance/check", "server/deploy/recover", "server/deploy/backup-sink/recover", "server/deploy/compose.other.yml", "scripts/ops/test_recover.py"];
  assert.deepEqual(unlisted([...missing, "scripts/update", "scripts/docs.test.mjs", "scripts/third-party-licenses/README.txt"], "[scripts/update](../../scripts/update)"), missing);
});

test("README Astro badge uses the package source and docs/mcp.md states the generated tool count", () => {
  const readme = read("README.md");
  const badge = /\[!\[Astro\]\((https:\/\/img\.shields\.io\/[^)]+)\)\]\(web\/package\.json\)/.exec(readme);
  assert.ok(badge, "README Astro badge should link to web/package.json");
  const source = new URL(badge[1]);
  assert.equal(source.pathname, "/github/package-json/dependency-version/cseed-org/officer-dashboard/astro");
  assert.equal(source.searchParams.get("filename"), "web/package.json");
  const count = JSON.parse(read("server/internal/api/mcp_tools.json")).tools.length;
  assert.ok(docs["mcp.md"].includes(`${count} tools, one per API endpoint`));
});

test("frontend route table covers current pages and login errors", () => {
  const routes = docs["frontend.md"].split("## Routes (for the Go server)")[1].split("## Preferences")[0];
  // `/launchpad` is written with its slash; `/admin/<section>` belongs to the /admin row.
  const pages = readdirSync(new URL("../web/src/pages", import.meta.url), { recursive: true })
    .map((file) => file.replaceAll("\\", "/"))
    .filter((file) => file.endsWith(".astro") && file !== "404.astro" && !file.includes("["))
    .map((file) => `/${file.replace(/\.astro$/, "").replace(/(^|\/)index$/, "$1")}`);
  assert.ok(pages.length >= 19, `only ${pages.length} pages found`);
  for (const route of [...pages, "/speakers", "/buildspace"]) {
    assert.ok(routes.includes(`\`${route}\``), `missing route ${route}`);
  }
  assert.ok(routes.includes("invite_unavailable"));
  const develop = normalizeProse(docs["frontend.md"].split("## Develop")[1].split("## Routes")[0]);
  assert.ok(develop.includes("open `/login`"));
  assert.ok(develop.includes("Developer mode panel"));
  assert.ok(develop.includes("[development](development.md#developer-mode-on-a-test-deployment)"));
  assert.ok(!develop.includes("dev: director / officer"));
});

test("pagination convention names offset and unpaginated exceptions", () => {
  const api = normalizeProse(docs["api.md"]);
  assert.ok(api.includes("Members instead uses `offset`/`limit`"));
  assert.ok(api.includes("contacts come as one unpaginated `items`"));
  assert.ok(api.includes("the register is one cohort at a time, with its activity paged by `activityCursor`"));
  assert.ok(!api.includes("Lists take `?cursor=&limit=`"));
});

test("calendar guides describe the current no-controls widget", () => {
  const calendar = normalizeProse(docs["calendar-widget.md"]);
  for (const view of ["Compact current week", "Expanded current week", "Six-week month grid"]) {
    assert.ok(calendar.includes(view), `missing automatic view ${view}`);
  }
  assert.ok(calendar.includes("no view, source, colour, weekend, subscribe or add-event controls"));
  assert.ok(calendar.includes("`GET /api/calendar/feed"));
  assert.ok(calendar.includes("keyed by range and time zone"));
  assert.ok(!calendar.includes("Options saves view"));
  assert.ok(!calendar.includes("keyed by sources and time zone"));
  assert.ok(normalizeProse(docs["launchpad-cohorts.md"]).includes("projects marked Shipped"));
});
