// What a style sheet may say. A line that has to differ says why:
//   /* stylelint-disable-next-line <rule> -- <reason> */
import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

const src = join(import.meta.dirname, 'src');
const TOKENS = 'web/src/styles/tokens.css';

/** Adds the variables that a component sets (style={{ '--x': … }}, setProperty) to those the sheets declare. */
const setInCode = {
  postcssPlugin: 'variables-set-in-code',
  Once(root) {
    const names = new Set();
    for (const file of readdirSync(src, { recursive: true })) {
      if (!/\.(tsx?|astro)$/.test(file)) continue;
      const text = readFileSync(join(src, file), 'utf8');
      for (const [, key, inline] of text.matchAll(/(?:setProperty\(\s*|[{,]\s*)['"`](--[\w-]+)['"`]\s*[:,]|style=\{?["'`](--[\w-]+):/g)) names.add(key ?? inline);
    }
    root.append(`:root {${[...names].map((name) => `${name}: initial;`).join('')}}`);
  },
};

const colour = `Use a colour from ${TOKENS}, such as var(--text), var(--muted), var(--line), var(--surface) or var(--c-blue), or a color-mix() of them. A new colour gets a variable there, with its dark value.`;
const size = `Use a size from ${TOKENS}: var(--fs-12), var(--fs-13) or var(--fs-14) for text, var(--fs-16), var(--fs-20) or var(--fs-28) for headings.`;
const radius = `Use a radius from ${TOKENS}: var(--radius-mark) 2px, var(--radius-box) 3px, var(--radius) 4px, var(--radius-item) 6px, var(--radius-control) 8px, var(--radius-panel) 10px, var(--radius-card) 12px, var(--radius-overlay) 14px, var(--radius-pill), or 50% for a circle.`;
const shadow = `Use var(--block-shadow) for a card, var(--overlay-shadow) for a menu or pop-up or var(--block-lift) for something held (${TOKENS}). A ring without blur may be drawn here: 0 0 0 2px var(--surface).`;
const breakpoint = 'Phones are (max-width: 767px), tablets (min-width: 768px) and (max-width: 1099px), wide windows (min-width: 1100px), small phones (max-width: 639px). For the room a part has, use @container.';
const weight = 'Name the element with one class. A sheet in a feature\'s folder already wins over shared styles, whatever their weight (layouts/LayerOrder.astro).';

const corner = String.raw`(var\(--(block-)?radius(-\w+)?\)|calc\(var\(--radius(-\w+)?\) - 1px\)|0)`;
const hue = String.raw`(var\(--[\w-]+\)|color-mix\(([^()]|\([^()]*\))*\))`;
const length = String.raw`-?[\d.]+(px)?`;
const layer = String.raw`(var\(--[\w-]*(shadow|lift)\)|(inset )?${length} ${length}( 0( ${length})?)? ${hue})`;

/** The values allowed for text sizes, radii and shadows. `own` is a size variable that one sheet has for itself. */
const values = (own = '--title-size') => [
  {
    'font-size': [new RegExp(`^var\\((--fs-[\\w-]+|--title-size|${own})\\)$`), 'inherit', '0'],
    font: ['inherit', new RegExp(`^([\\w-]+ )*var\\((--fs-[\\w-]+|${own})\\)(/[\\d.]+)? \\D`)],
    '/^border(-\\w+)*-radius$/': [new RegExp(`^${corner}( ${corner}){0,3}$`), '50%', 'inherit'],
    '/^(-webkit-)?box-shadow$/': [new RegExp(`^${layer}(,\\s*${layer})*$`), 'none', 'inherit'],
    'text-shadow': [/^var\(--[\w-]*shadow\)$/, 'none', 'inherit'],
  },
  { message: (property, value) => `${property}: ${value} is a value of its own. ${property.startsWith('font') ? size : property.endsWith('shadow') ? shadow : radius}` },
];

export default {
  reportNeedlessDisables: true,
  reportInvalidScopeDisables: true,
  reportDescriptionlessDisables: true,
  reportUnscopedDisables: true,
  referenceFiles: ['src/**/!(tokens).css', { files: 'src/styles/tokens.css', loader: setInCode }],
  rules: {
    'no-unknown-custom-properties': [true, { message: (name) => `${name} is not set anywhere. Correct the name, or take one from ${TOKENS}.` }],
    'color-no-hex': [true, { message: (value) => `${value} is a colour of its own. ${colour}` }],
    'color-named': ['never', { message: (value) => `${value} is a colour of its own. ${colour}` }],
    'function-disallowed-list': [
      ['/^(rgba?|hsla?|hwb|lab|lch|oklab|oklch|color)$/i', '/^drop-shadow$/i'],
      { message: (name) => (/shadow/i.test(name) ? `${name}() is a shadow of its own. ${shadow}` : `${name}() is a colour of its own. ${colour}`) },
    ],
    'declaration-property-value-allowed-list': values(),
    'property-disallowed-list': [['/^--(fs|title|radius|block-radius)(-|$)/', '/^--[\\w-]+-(shadow|lift)$/'], { message: (name) => `${name} belongs to the scale. Set it in ${TOKENS}, where every sheet finds it.` }],
    'media-feature-name-value-allowed-list': [
      {
        'min-width': ['768px', '1100px'],
        'max-width': ['374px', '480px', '599px', '639px', '767px', '860px', '900px', '1099px', '1340px'],
        width: ['767px'],
      },
      { message: (name, value) => `${name}: ${value} is a breakpoint of its own. ${breakpoint}` },
    ],
    'declaration-no-important': [true, { message: `Remove !important. ${weight}` }],
    'selector-max-specificity': ['0,5,1', { message: (selector, max) => `${selector} weighs more than ${max}. ${weight}` }],

    'at-rule-no-unknown': true,
    'block-no-empty': true,
    'custom-property-no-missing-var-function': true,
    'declaration-block-no-duplicate-custom-properties': true,
    'declaration-block-no-duplicate-properties': true,
    'declaration-block-no-shorthand-property-overrides': true,
    'declaration-property-value-no-unknown': true,
    'function-no-unknown': true,
    'media-feature-name-no-unknown': true,
    'no-duplicate-selectors': true,
    'no-invalid-double-slash-comments': true,
    'no-unknown-animations': true,
    'property-no-unknown': true,
    'selector-pseudo-class-no-unknown': true,
    'selector-pseudo-element-no-unknown': true,
    'unit-no-unknown': true,
  },
  overrides: [
    { files: ['src/ui/onboarding/intro.css'], rules: { 'declaration-property-value-allowed-list': values('--wi-fs') } },
    {
      files: ['src/styles/tokens.css'],
      rules: { 'color-no-hex': null, 'function-disallowed-list': null, 'property-disallowed-list': null, 'no-duplicate-selectors': null },
    },
  ],
};
