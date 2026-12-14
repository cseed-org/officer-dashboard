// Older violations are counted in eslint-suppressions.json; `npx eslint src --prune-suppressions` lowers them.
import parser from '@typescript-eslint/parser';
import hooks from 'eslint-plugin-react-hooks';

const boundary = (files, folders) => ({
  files: [files],
  rules: { 'no-restricted-imports': ['error', { patterns: [{ regex: `(^|/)(${folders})/`, message: `${files} may not import from ${folders}.` }] }] },
});

export default [
  {
    files: ['src/**/*.{ts,tsx}'],
    languageOptions: { parser },
    plugins: { 'react-hooks': hooks }, // goes by the hook's name, so preact/hooks works
    rules: { 'react-hooks/rules-of-hooks': 'error', 'react-hooks/exhaustive-deps': 'error' },
  },
  boundary('src/lib/**', 'ui'),
  boundary('src/ui/components/**', 'views|pages|settings'),
  boundary('src/ui/views/**', 'pages'),
];
