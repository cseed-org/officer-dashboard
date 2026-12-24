// Each line below is wrong, and `npm run lint` must say so: a change of the configs can't switch a rule off unnoticed.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import test from 'node:test';
import { ESLint } from 'eslint';
import stylelint from 'stylelint';

const cwd = join(import.meta.dirname, '..');

const SHEET = [
  ['no-unknown-custom-properties', '.a {color:var(--txet);}', /tokens\.css/],
  ['color-no-hex', '.a {color:#123456;}', /tokens\.css/],
  ['color-no-hex', '.a {--mine:#123456;}'],
  ['color-named', '.a {color:white;}', /tokens\.css/],
  ['function-disallowed-list', '.a {background:rgb(0 0 0 / .2);}', /colour.*tokens\.css/],
  ['function-disallowed-list', '.a {color:RGB(1 2 3);}'],
  ['function-disallowed-list', '.a {filter:drop-shadow(0 2px 4px var(--text));}', /shadow.*tokens\.css/],
  ['declaration-property-value-allowed-list', '.a {font-size:13px;}', /var\(--fs-13\)/],
  ['declaration-property-value-allowed-list', '.a {font-size:var(--title-top);}'],
  ['declaration-property-value-allowed-list', '.a {font-size:var(--wi-fs);}'],
  ['declaration-property-value-allowed-list', '.a {font:13px/1.5 var(--mono);}', /var\(--fs-13\)/],
  ['declaration-property-value-allowed-list', '.a {border-radius:3px;}', /var\(--radius-box\) 3px/],
  ['declaration-property-value-allowed-list', '.a {border-top-left-radius:5px;}'],
  ['declaration-property-value-allowed-list', '.a {box-shadow:0 4px 12px var(--line);}', /var\(--block-shadow\)/],
  ['declaration-property-value-allowed-list', '.a {text-shadow:0 2px 4px var(--text);}', /var\(--block-shadow\)/],
  ...['--fs-19', '--title-size', '--radius', '--radius-mine', '--block-radius', '--my-shadow', '--my-lift'].map((name) => ['property-disallowed-list', `.a {${name}:7px;}`, /tokens\.css/]),
  ['media-feature-name-value-allowed-list', '@media (max-width:700px) {.a {margin:0;}}', /767px/],
  ['media-feature-name-value-allowed-list', '@media (width <= 700px) {.a {margin:0;}}'],
  ['declaration-no-important', '.a {margin:0 !important;}'],
  ['selector-max-specificity', '#a .b {margin:0;}'],
  ['at-rule-no-unknown', '@meda (x) {.a {margin:0;}}'],
  ['block-no-empty', '.a {}'],
  ['custom-property-no-missing-var-function', '.a {color:--text;}'],
  ['declaration-block-no-duplicate-custom-properties', '.a {--x:1;--y:2;--x:3;}'],
  ['declaration-block-no-duplicate-properties', '.a {margin:0;margin:12px;}'],
  ['declaration-block-no-shorthand-property-overrides', '.a {margin-top:1px;margin:0;}'],
  ['declaration-property-value-no-unknown', '.a {display:flexx;}'],
  ['function-no-unknown', '.a {width:clac(1px + 2px);}'],
  ['media-feature-name-no-unknown', '@media (max-widht:767px) {.a {margin:0;}}'],
  ['no-duplicate-selectors', '.a {margin:0;} .b {margin:0;} .a {padding:0;}'],
  ['no-invalid-double-slash-comments', '.a {//margin:0;\n}'],
  ['no-unknown-animations', '.a {animation:enterr 1s;}'],
  ['property-no-unknown', '.a {colour:inherit;}'],
  ['selector-pseudo-class-no-unknown', '.a:hoover {margin:0;}'],
  ['selector-pseudo-element-no-unknown', '.a::befor {margin:0;}'],
  ['unit-no-unknown', '.a {margin:1pxx;}'],
  ['--report-needless-disables', '/* stylelint-disable-next-line color-no-hex -- a reason */\n.a {margin:0;}'],
  ['--report-descriptionless-disables', '/* stylelint-disable-next-line color-no-hex */\n.a {color:#123456;}'],
  ['--report-unscoped-disables', '/* stylelint-disable-next-line -- a reason */\n.a {color:#123456;}'],
];

const SHEET_OK = [
  '.a {color:transparent;fill:currentColor;border-radius:50%;box-shadow:inset 0 0 0 1px var(--line), var(--overlay-shadow);}',
  '.a {font:var(--fs-12)/1.4 var(--mono);font-size:var(--title-size);border-radius:var(--radius) 0;}',
  '@media (width > 767px) {.a {margin:0;}} @container (max-width:555px) {.a {margin:0;}}',
];

test('a sheet with a value or a slip of its own fails', async () => {
  const lint = async (code) => (await stylelint.lint({ code, codeFilename: join(cwd, 'src/ui/a/a.css'), cwd })).results[0].warnings;
  const [found, fine] = await Promise.all([Promise.all(SHEET.map(([, css]) => lint(css))), Promise.all(SHEET_OK.map(lint))]);
  SHEET.forEach(([rule, css, says = /./], i) => {
    const hit = found[i].find((w) => w.rule === rule);
    assert.ok(hit, `${rule} lets this through: ${css}`);
    assert.match(hit.text, says);
  });
  assert.deepEqual(fine.flat(), []);
});

const wrong = [
  `<i style={{ color: '#a33732' }} />`, `<i style={{ color: 'red' }} />`, `<i style={{ background: 'rgb(0 0 0 / .2)' }} />`, '<i style={{ border: `1px solid #fff` }} />',
  `<i style={{ '--hue': '#123456' }} />`, `<i style={{ color: on ? 'red' : 'var(--text)' }} />`, `<i style="color:#123456" />`,
  `<i style={{ fontSize: 13 }} />`, `<i style={{ fontSize: '13px' }} />`, `<i style={{ borderRadius: '5px' }} />`, `<i style={{ borderRadius: on ? 5 : 0 }} />`, `<i style={{ boxShadow: '0 1px 2px var(--line)' }} />`,
  `<i style={{ background: 'red' }} />`, `<i style={{ background: 'oklch(50% 0.2 30)' }} />`, '<i style={{ fontSize: `13px` }} />', '<i style={{ color: `red` }} />', `<i style={{ color: on ? hue : size ? 'red' : hue }} />`,
  `<i style={on ? { color: 'red' } : undefined} />`, `<i style="font-size:13px" />`, `<text font-size="13" />`, `<text fontSize={13} />`,
  '<i style={{ border: `${size}px solid #fff` }} />', '<i style={{ border: `1px solid ${on ? "#fff" : hue}` }} />', '<i style={{ background: `linear-gradient(#fff, ${hue})` }} />', '<i style={{ boxShadow: `0 0 ${size}px #000` }} />',
  '<i style={`color:#fff;width:${size}px`} />', `<i style={{ boxShadow: 'var(--block-shadow), 0 0 5px #fff' }} />`, `<i style={{ ...(on && { color: 'red' }) }} />`, `<i style={{ ...(on ? { color: 'red' } : {}) }} />`, `<i style={{ ...(on && { fontSize: 13 }) }} />`,
  `<i style={{ border: size + 'px solid #fff' }} />`, `<i style={{ border: '1px solid ' + (on ? '#fff' : hue) }} />`, `<i style={{ background: 'linear-gradient(#fff, ' + hue + ')' }} />`, `<i style={'color:#fff;width:' + size + 'px'} />`, `<i style={{ fontSize: 13 + 'px' }} />`,
  '<i style={{ fontSize: `${on ? 13 : 12}px` }} />', '<i style={{ borderRadius: `${on ? 5 : 8}px` }} />', '<i style={{ color: `${on ? "red" : "blue"}` }} />', '<i style={`color:${on ? "red" : "blue"}`} />',
  `<path fill="#123456" />`, `<path stroke="white" />`, `<path fill={'red'} />`, `<path fill={on ? 'red' : 'none'} />`,
];
const right = [
  `<i style={{ color: 'var(--text)', fontSize: 'var(--fs-13)', borderRadius: '50%', boxShadow: 'none', width: 12 }} />`, `<i style={{ '--hue': hue, color: hue, fontSize: size, borderRadius: 0 }} />`,
  '<i style={{ height: `${size}px`, fontSize: `${size}px` }} />', `<path fill="none" stroke="currentColor" stroke-width="3" />`, `<path fill={on === 'red' ? 'var(--text)' : 'none'} />`, `<Icon name="flag" stroke={2.25} />`,
  `<i style={{ color: hueColor(on ? 'blue' : 'ink') }} />`, `<path fill={hueColor(on ? 'blue' : 'ink')} stroke={hueColor(hue || 'blue')} />`, `<i style={{ color: palette[on ? 'primary' : 'secondary'], background: palette[hue ?? 'other'] }} />`,
  `<i style={{ fontSize: scale(on ? 2 : 1) }} />`, '<i style={{ borderRadius: `${size / (on ? 2 : 4)}px` }} />', `<i style={{ color: hue === '#fff' ? size : hue }} />`, `<i style={{ color: on ? 'var(--text)' : '', fontSize: on ? 'var(--fs-13)' : '' }} />`,
  `<i style={{ background: 'linear-gradient(var(--c-blue), transparent)' }} />`, `<i style={{ background: 'url(#abc)' }} />`, `<i style={hueStyle({ color: 'blue' })} />`, `<text font-size="var(--fs-13)" />`,
  ...['initial', 'unset', 'revert', 'revert-layer', 'inherit'].map((word) => `<i style={{ background: '${word}', fontSize: '${word}' }} />`), `<i style={{ ...hueStyle('blue'), ...(on && { color: hue }) }} />`,
  `<i style={{ fontSize: size + 2, borderRadius: size + (on ? 2 : 4) }} />`, `<i style={{ fontSize: size + 'px', borderRadius: size * 2 + 'px', color: 'var(--c-' + hue + ')' }} />`, `<i style={'width:' + size + 'px'} />`, '<i style={{ fontSize: `${on ? "var(--fs-13)" : "var(--fs-12)"}` }} />',
  '<i style={{ borderRadius: `${size ?? 0}px`, fontSize: `${on ? 0 : size}%` }} />', `<i style={{ borderRadius: '0px', boxShadow: 'none' }} />`,
  '<i style={{ background: `url(${hue}#abc)`, border: `${size}px solid var(--line)` }} />', '<i style={`color:var(--text);width:${size}px`} />', '<i style={{ width: `${size + (on ? 2 : 0)}px`, color: `var(--c-${hue})` }} />',
];

test('a component with a colour, size, radius or shadow of its own fails', async () => {
  const eslint = new ESLint({ cwd });
  // Some folders have a config block of their own, so each is tried.
  for (const folder of ['src/ui', 'src/ui/components', 'src/ui/views', 'src/lib']) {
    const lint = async (jsx) => (await eslint.lintText(`export const A = ({ on, hue, size }) => ${jsx};`, { filePath: join(cwd, folder, 'A.tsx') }))[0].messages;
    for (const jsx of wrong) {
      const [hit, ...rest] = await lint(jsx);
      assert.equal(hit?.ruleId, 'local/style-values', `${folder} lets this through: ${jsx}`);
      assert.match(hit.message, /tokens\.css/);
      assert.deepEqual(rest, [], jsx);
    }
    for (const jsx of right) assert.deepEqual(await lint(jsx), [], jsx);
  }
});
