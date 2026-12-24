// Older violations are counted in eslint-suppressions.json; `npx eslint src --prune-suppressions` lowers them.
import parser from '@typescript-eslint/parser';
import hooks from 'eslint-plugin-react-hooks';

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
    plugins: { 'react-hooks': hooks }, // goes by the hook's name, so preact/hooks works
    rules: {
      'react-hooks/rules-of-hooks': 'error', 'react-hooks/exhaustive-deps': 'error',
      'no-restricted-globals': ['error', ...boxes.map((name) => ({ name, message: ask }))],
      'no-restricted-properties': ['error', ...['window', 'globalThis', 'self'].flatMap((object) => boxes.map((property) => ({ object, property, message: ask })))],
    },
  },
  boundary('src/lib/**', 'ui'),
  boundary('src/ui/components/**', 'views|pages|settings'),
  boundary('src/ui/views/**', 'pages'),
];
