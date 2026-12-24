// Older violations are counted in eslint-suppressions.json; `npx eslint src --prune-suppressions` lowers them.
import parser from '@typescript-eslint/parser';
import hooks from 'eslint-plugin-react-hooks';

// Colours, sizes, radii and shadows typed in a component. Sheets: stylelint.config.mjs.
const TOKENS = 'web/src/styles/tokens.css';
const PAINT = /^(fill|stroke|background|[\w-]*color)$/i;
const SIZE = /^(font-?size|border[\w-]*radius|(box|text)-?shadow)$/i;
const RAW_COLOUR = /#[\da-f]{3,8}\b|\b(rgba?|hsla?|hwb|lab|lch|oklab|oklch|color)\(/i;
const FREE = /^(none|currentcolor|transparent|canvas(text)?|inherit|initial|unset|revert(-layer)?)?$/i;

/** What an expression can turn out to be: itself, or a side of a condition. What a call, an index or a test is given is not. */
const outcomes = (node) => {
  switch (node?.type) {
    case 'JSXExpressionContainer': case 'TSAsExpression': case 'TSSatisfiesExpression': case 'TSNonNullExpression': return outcomes(node.expression);
    case 'ConditionalExpression': return [node.consequent, node.alternate].flatMap(outcomes);
    case 'LogicalExpression': return [node.left, node.right].flatMap(outcomes);
    default: return node ? [node] : [];
  }
};
const join = (parts) => parts.reduce((texts, values) => texts.flatMap((text) => values.map((value) => text + (value ?? '${}'))), ['']);
/** Every string or number an expression can give, as typed: undefined, or ${} inside a text, for one worked out while the page runs. */
const written = (expression) => outcomes(expression).flatMap((node) => {
  if (node.type === 'Literal') return [node.value];
  if (node.type === 'TemplateLiteral') return join(node.quasis.flatMap((text, i) => [...(i ? [written(node.expressions[i - 1])] : []), [text.value.cooked]]));
  const sides = node.type === 'BinaryExpression' && node.operator === '+' ? [node.left, node.right].map(written) : [];
  return sides.flat().some((value) => typeof value === 'string') ? join(sides) : [undefined]; // a sum of numbers is worked out
});

const fault = (name, value) => {
  if (typeof value !== 'string') return typeof value === 'number' && value !== 0 && SIZE.test(name) && 'size';
  const text = value.replace(/url\([^)]*\)|--[\w-]+/g, '').trim();
  const raw = RAW_COLOUR.test(text), free = value.includes('${') || FREE.test(text);
  if (SIZE.test(name)) return (raw || !(free || /^(0[a-z%]*|50%|var\(.*)$/.test(text))) && 'size';
  return (raw || (!free && PAINT.test(name) && /^[a-z]+$/i.test(text))) && 'colour';
};

const styleValues = {
  meta: {
    type: 'problem',
    messages: {
      colour: `Use a colour variable from ${TOKENS}, such as var(--text), var(--muted) or var(--c-blue). A new colour gets a variable there, with its dark value.`,
      size: `Use a size, radius or shadow variable from ${TOKENS}, such as var(--fs-13), var(--radius-control) or var(--block-shadow), best in the sheet beside the component.`,
    },
  },
  create(context) {
    const check = (name, node, kinds = ['colour', 'size']) => {
      if (!kinds.includes(SIZE.test(name) ? 'size' : 'colour')) return; // before every text is worked out
      for (const value of outcomes(node)) {
        const messageId = written(value).map((text) => fault(String(name), text)).find(Boolean);
        if (messageId) context.report({ node: value, messageId });
      }
    };
    const keyOf = (property) => (property.computed ? '' : property.key.name ?? property.key.value);
    const walk = (style) => {
      for (const p of style.properties ?? []) if (p.type === 'Property') check(keyOf(p), p.value, ['colour']); else outcomes(p.argument).forEach(walk);
    };
    return {
      JSXAttribute({ name: { name }, value }) {
        if (PAINT.test(name) || SIZE.test(name)) check(name, value);
        if (name !== 'style') return;
        for (const style of outcomes(value)) {
          walk(style);
          const lines = written(style).flatMap((text = '') => (String(text).includes('${') ? [`:${text}`] : String(text).split(';')));
          const faults = lines.map((line) => line.split(':')).map(([key, ...rest]) => fault(key.trim(), rest.join(':').trim()));
          for (const messageId of new Set(faults.filter(Boolean))) context.report({ node: style, messageId });
        }
      },
      // Also in an object that a style gets later.
      Property(node) { check(keyOf(node), node.value, ['size']); },
    };
  },
};

const boundary = (files, folders) => {
  const message = `${files} may not import from ${folders}.`;
  const path = `/(^|\\u002F)(${folders})\\u002F/`; // a selector's regex can't hold a slash
  return {
    files: [files],
    rules: {
      'no-restricted-imports': ['error', { patterns: [{ regex: `(^|/)(${folders})/`, message }] }],
      'no-restricted-syntax': ['error', { selector: `:matches(ImportExpression, TSImportType)[source.value=${path}]`, message }],
    },
  };
};

const ask = 'Ask with useAsk (web/src/ui/components/ask.tsx), and say what happened in a Notice: the browser\'s own box blocks the page.';
const boxes = ['confirm', 'alert', 'prompt'];

export default [
  {
    files: ['src/**/*.{ts,tsx}'],
    languageOptions: { parser },
    plugins: { 'react-hooks': hooks, local: { rules: { 'style-values': styleValues } } }, // hooks go by their name, so preact/hooks works
    rules: {
      'local/style-values': 'error',
      'react-hooks/rules-of-hooks': 'error', 'react-hooks/exhaustive-deps': 'error',
      'no-restricted-globals': ['error', ...boxes.map((name) => ({ name, message: ask }))],
      'no-restricted-properties': ['error', ...['window', 'globalThis', 'self'].flatMap((object) => boxes.map((property) => ({ object, property, message: ask })))],
    },
  },
  boundary('src/lib/**', 'ui'),
  boundary('src/ui/components/**', 'views|pages|settings'),
  boundary('src/ui/views/**', 'pages'),
];
