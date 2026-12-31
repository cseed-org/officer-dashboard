// The contrast rules of web/design/spec.md, on the colours the style sheets have now.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

const css = readFileSync(new URL("../web/src/styles/tokens.css", import.meta.url), "utf8").replace(/\/\*[^]*?\*\//g, "");

/** The custom properties set by every `selector {…}` block. */
function tokens(selector) {
  const found = {};
  for (const [, of, body] of css.matchAll(/([^{};]+)\{([^{}]*)\}/g)) {
    if (of.trim() !== selector) continue;
    for (const [, name, value] of body.matchAll(/(--[\w-]+)\s*:\s*([^;]+)/g)) found[name] = value.trim();
  }
  return found;
}
const light = tokens(":root");
const dark = tokens(':root[data-theme="dark"]');
const THEMES = { light, dark: { ...light, ...dark } };
const HUES = ["blue", "amber", "teal", "coral", "violet", "green", "pink", "brown", "olive", "slate"].map((hue) => `--c-${hue}`);

const channels = (hex) => {
  assert.match(hex ?? "", /^#[0-9a-f]{6}$/i, "a colour written as #rrggbb");
  return [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));
};
const luminance = (rgb) => {
  const [r, g, b] = rgb.map((v) => v / 255).map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};
const ratio = (a, b) => {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
};

/** [what is drawn, the surfaces under it, the least ratio, the only theme it holds in]. `tint` is each hue mixed into --surface, as chips and events have it. */
const TEXT = 4.5;
const MARK = 3;
const PAIRS = [
  ["--text", ["--bg", "--surface", "--sunken", "--hover", "tint"], TEXT],
  ["--muted", ["--bg", "--surface", "--sunken", "--hover", "tint"], TEXT],
  ["--positive", ["--surface", "--sunken"], TEXT],
  ["--negative", ["--surface"], TEXT],
  ["--attention", ["--surface"], TEXT],
  ["--info", ["--surface"], TEXT],
  ["--bg", ["--text"], TEXT],
  ["--control", ["--surface"], MARK],
  ...HUES.map((hue) => [hue, ["--surface"], MARK]),
  // The focus ring, the current page and the meter. On a light surface yellow is 1.5:1: the ring around
  // it in --text, the weight or the words have to say it there.
  ["--brand", ["--bg", "--surface", "--sunken", "--line"], MARK, "dark"],
  ["--brand-ink", ["--paper", "--paper-raised"], TEXT],
  ["--brand-ink-soft", ["--paper"], TEXT],
  ["--brand-control", ["--paper"], MARK],
];

for (const [theme, value] of Object.entries(THEMES)) {
  test(`text, marks and control edges stand out enough in the ${theme} theme`, () => {
    const tint = parseFloat(value["--tint"]) / 100;
    assert.ok(tint > 0 && tint < 1, "--tint is a percentage");
    const surface = channels(value["--surface"]);
    const low = [];
    for (const [ink, grounds, least, only = theme] of PAIRS) for (const ground of only === theme ? grounds : []) {
      const under = ground === "tint"
        ? HUES.map((hue) => [`${hue} tint`, channels(value[hue]).map((v, i) => v * tint + surface[i] * (1 - tint))])
        : [[ground, channels(value[ground])]];
      for (const [name, rgb] of under) {
        const r = ratio(channels(value[ink]), rgb);
        if (r < least) low.push(`${ink} on ${name}: ${r.toFixed(2)}:1, needs ${least}:1`);
      }
    }
    assert.deepEqual(low, [], "change the colour in web/src/styles/tokens.css");
  });
}

test("the check on a contact type's swatch stands out on each colour, in both themes", () => {
  const sheet = readFileSync(new URL("../web/src/ui/views/contacts/contacts.css", import.meta.url), "utf8");
  const dot = /\.contact-type-swatch-dot \{([^}]*)\}/.exec(sheet)?.[1] ?? "";
  assert.match(dot, /background:var\(--hue\)/);
  const check = /(?:^|;)color:var\((--[\w-]+)\)/.exec(dot)?.[1];
  assert.ok(check, "the check's colour is a token");
  const low = [];
  for (const [theme, value] of Object.entries(THEMES)) for (const hue of HUES) {
    const r = ratio(channels(value[check] ?? light[check]), channels(value[hue]));
    if (r < MARK) low.push(`${check} on ${hue} in ${theme}: ${r.toFixed(2)}:1, needs ${MARK}:1`);
  }
  assert.deepEqual(low, []);
});

test("no colour waits for a system theme: the page is always light or dark", () => {
  assert.ok(Object.keys(dark).length > 20);
  assert.deepEqual(tokens(':root[data-theme="system"]'), {});
});
