import type { Config } from 'jest';

// The clipboard tests use the assistant's real Markdown parser. Transform
// the ESM-only unified packages and their dependencies for Jest's CJS runtime.
const markdownModules = [
  'unified|remark|rehype|micromark|mdast|hast|unist|vfile',
  'bail|devlop|escape-string-regexp|hastscript|is-plain-obj|trough|zwitch',
  'ccount|character-entities|decode-named-character-reference|longest-streak',
  'markdown-table|trim-lines|html-void-elements|property-information',
  'comma-separated-tokens|space-separated-tokens|web-namespaces',
].join('|');

const config: Config = {
  testEnvironment: 'jsdom',
  transformIgnorePatterns: [`/node_modules/(?!(?:${markdownModules})(?:-|/))`],
  transform: {
    // Local wrapper around esbuild-jest that also defines import.meta.env;
    // see jest-esbuild-transformer.cjs
    '^.+\\.(ts|tsx|js|jsx)$': '<rootDir>/jest-esbuild-transformer.cjs',
  },
  moduleNameMapper: {
    // Asset/style stubs must precede the `@/` alias — the alias rewrites
    // `@/assets/x.png` to a real path and only the first matching mapper runs.
    '\\.(css|less|scss|sass)$': '<rootDir>/__mocks__/styleMock.js',
    '\\.(jpg|jpeg|png|gif|svg|webp)(\\?raw)?$':
      '<rootDir>/__mocks__/fileMock.js',
    // Drags the app shell (routes/react-router) into jsdom; see __mocks__
    '^@/components/layout-recognize-form-field$':
      '<rootDir>/__mocks__/layout-recognize-form-field.js',
    // The app shell itself: createBrowserRouter runs at module scope and
    // needs the fetch Request global, which jsdom does not provide.
    '^@/routes$': '<rootDir>/__mocks__/routes.js',
    // Keep the OSS no-op mapping ahead of the generic `@/` mapping.
    '^@/ee/(.*)$': '<rootDir>/src/ee-stub/$1',
    '^@/(.*)$': '<rootDir>/src/$1',
    '^human-id$': '<rootDir>/__mocks__/human-id.js',
  },
  // d3-force and its d3-* dependencies ship as ESM only. The ontology layout
  // imports them at module scope, so without this jest cannot even parse the
  // module under test — the failure looks like a syntax error in the test file.
  // react-resizable-panels ships ESM too, and the canvas editor uses the shared
  // resizable primitives.
  transformIgnorePatterns: [
    '/node_modules/(?!(d3-force|d3-dispatch|d3-quadtree|d3-timer|react-resizable-panels)/)',
  ],
  setupFilesAfterEnv: ['<rootDir>/jest-setup.ts'],
  collectCoverageFrom: [
    'src/**/*.{ts,tsx,js,jsx}',
    '!src/.umi/**',
    '!src/.umi-test/**',
    '!src/.umi-production/**',
    '!**/*.d.ts',
    '!coverage/**',
    '!dist/**',
    '!config/**',
    '!mock/**',
  ],
  coverageThreshold: {
    global: {
      lines: 1,
    },
  },
  testPathIgnorePatterns: ['/node_modules/', '/dist/'],
};

export default config;
