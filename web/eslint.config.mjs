// Older violations are counted in eslint-suppressions.json; `npx eslint src --prune-suppressions` lowers them.
import parser from '@typescript-eslint/parser';
import hooks from 'eslint-plugin-react-hooks';

// Values typed in a component. One worked out while the page runs stays free. Sheets: stylelint.config.mjs.
const TOKENS = 'web/src/styles/tokens.css';
const attribute = (name) => `JSXAttribute[name.name=${name}]`;
/** The strings and numbers written as the value of `owner`, also as one side of a condition. */
const typed = (owner, test) => ['', ' > JSXExpressionContainer', ' :matches(ConditionalExpression, LogicalExpression)'].map((way) => `${owner}${way} > Literal${test}`).join(', ');
const PAINT = '/^(?!(none|currentcolor|transparent|inherit|canvas(text)?)$|(var|url|color-mix)\\()/i';
const styleValues = [
  {
    selector: [
      typed(attribute('/^(fill|stroke|color|stop-?color|flood-?color)$/i'), `[value=${PAINT}]`),
      typed(`${attribute('"style"')} Property[key.name=/^(fill|stroke|color|\\w+Color)$/]`, `[value=${PAINT}]`),
      ...['Literal[value', 'TemplateElement[value.raw'].map((text) => `${attribute('"style"')} ${text}=/#[0-9a-f]{3,8}\\b|\\b(rgb|hsl)a?\\(/i]`),
    ].join(', '),
    message: `Use a colour variable from ${TOKENS}, such as var(--text), var(--muted) or var(--c-blue). A new colour gets a variable there, with its dark value.`,
  },
  {
    selector: ['[value=/^(?!(none|inherit|0|50%)$|var\\()/]', '[value>0]'].map((test) => typed('Property[key.name=/^(fontSize|borderRadius|border\\w+Radius|boxShadow|textShadow)$/]', test)).join(', '),
    message: `Use a size, radius or shadow variable from ${TOKENS}, such as var(--fs-13), var(--radius-control) or var(--block-shadow), best in the sheet beside the component.`,
  },
];

const boundary = (files, folders) => {
  const message = `${files} may not import from ${folders}.`;
  const path = `/(^|\\u002F)(${folders})\\u002F/`; // a selector's regex can't hold a slash
  return {
    files: [files],
    rules: {
      'no-restricted-imports': ['error', { patterns: [{ regex: `(^|/)(${folders})/`, message }] }],
      'no-restricted-syntax': ['error', { selector: `:matches(ImportExpression, TSImportType)[source.value=${path}]`, message }, ...styleValues], // replaces the list below
    },
  };
};

const ask = 'Ask with useAsk (web/src/ui/components/ask.tsx), and say what happened in a Notice: the browser\'s own box blocks the page.';
const boxes = ['confirm', 'alert', 'prompt'];

export default [
  {
    files: ['src/**/*.{ts,tsx}'],
    languageOptions: { parser },
    plugins: { 'react-hooks': hooks }, // goes by the hook's name, so preact/hooks works
    rules: {
      'no-restricted-syntax': ['error', ...styleValues],
      'react-hooks/rules-of-hooks': 'error', 'react-hooks/exhaustive-deps': 'error',
      'no-restricted-globals': ['error', ...boxes.map((name) => ({ name, message: ask }))],
      'no-restricted-properties': ['error', ...['window', 'globalThis', 'self'].flatMap((object) => boxes.map((property) => ({ object, property, message: ask })))],
    },
  },
  boundary('src/lib/**', 'ui'),
  boundary('src/ui/components/**', 'views|pages|settings'),
  boundary('src/ui/views/**', 'pages'),
];
