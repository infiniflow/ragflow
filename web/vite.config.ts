import { inspectorServer } from '@react-dev-inspector/vite-plugin';
import react from '@vitejs/plugin-react';
import path from 'path';
import { defineConfig, loadEnv } from 'vite';
import { createHtmlPlugin } from 'vite-plugin-html';
import { viteStaticCopy } from 'vite-plugin-static-copy';
import { appName } from './src/conf.json';

// Inject code location data attributes for react-dev-inspector
const inspectorBabelPlugin = (): import('vite').Plugin => ({
  name: 'inspector-babel',
  enforce: 'pre' as const,
  async transform(code: string, id: string) {
    if (id.includes('node_modules')) return;
    if (!/\.[jt]sx$/.test(id)) return;

    // Dynamically import babel transform to inject data attributes
    const { transform } = await import('@react-dev-inspector/babel-plugin');
    return {
      code: transform({
        filePath: id,
        sourceCode: code,
      }),
      map: null,
    };
  },
});

type MinifyValue = boolean | 'esbuild' | 'terser';

function resolveMinify(value: string | undefined): MinifyValue {
  if (value === undefined) return 'terser';
  const lower = value.toLowerCase();
  if (lower === 'false') return false;
  if (lower === 'esbuild') return 'esbuild';
  if (lower === 'terser') return 'terser';
  return 'terser';
}

async function isDesktopBackendRunning(apiTarget: string): Promise<boolean> {
  // Retry briefly: the desktop sidecar may be starting up alongside `npm run
  // dev`. Without a short retry window, a sidecar that begins listening even
  // 500ms after Vite starts would lock this session into server routes and
  // server-only navigation for its entire lifetime. Explicit VITE_TARGET=desktop
  // or `npm run dev:desktop` (mode === 'desktop') remains the zero-delay option.
  for (let attempt = 0; attempt < 8; attempt++) {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 300);
    try {
      const response = await fetch(
        `${apiTarget.replace(/\/$/, '')}/api/v1/capabilities`,
        { signal: controller.signal },
      );
      if (response.ok) {
        const payload = (await response.json()) as {
          data?: { desktop?: boolean };
        };
        return Boolean(payload?.data?.desktop);
      }
    } catch {
      // Backend not listening yet; retry after a short pause.
    } finally {
      clearTimeout(timer);
    }
    if (attempt < 7) {
      await new Promise((resolve) => setTimeout(resolve, 250));
    }
  }
  return false;
}

async function resolveDesktopTarget(
  mode: string,
  command: string,
  env: Record<string, string>,
  apiTarget: string,
): Promise<boolean> {
  const explicit = process.env.VITE_TARGET || env.VITE_TARGET || '';
  if (explicit === 'desktop') return true;
  if (explicit === 'server') return false;
  if (mode === 'desktop') return true;
  if (command === 'serve') return isDesktopBackendRunning(apiTarget);
  return false;
}

// https://vitejs.dev/config/
export default defineConfig(async ({ mode, command }) => {
  // Load env from .env file (also loads .env.local, .env.[mode], .env.[mode].local)
  const env = loadEnv(mode, process.cwd(), '');
  // VITE_API_URL lets dev point at a desktop sidecar on a non-default HTTP
  // port (e.g. when 9380 is already taken by a server instance).
  const apiTarget =
    process.env.VITE_API_URL || env.VITE_API_URL || 'http://127.0.0.1:9380/';
  const desktopTarget = await resolveDesktopTarget(
    mode,
    command,
    env,
    apiTarget,
  );

  // The frontend serves only the Go backend.
  const proxy = {
    '/api/v1/admin': {
      target: 'http://127.0.0.1:9381/',
      changeOrigin: true,
      ws: true,
    },
    '/api': {
      target: apiTarget,
      changeOrigin: true,
      ws: true,
    },
    '/v1': {
      target: apiTarget,
      changeOrigin: true,
      ws: true,
    },
  };

  return {
    plugins: [
      inspectorBabelPlugin(),
      react(),
      viteStaticCopy({
        targets: [
          {
            src: 'src/conf.json',
            dest: './',
          },
          {
            src: 'node_modules/monaco-editor/min/vs/',
            dest: './',
          },
          {
            src: 'node_modules/pdfjs-dist/cmaps/',
            dest: 'pdfjs-dist/',
          },
          {
            src: 'node_modules/pdfjs-dist/standard_fonts/',
            dest: 'pdfjs-dist/',
          },
        ],
      }),
      createHtmlPlugin({
        inject: {
          data: {
            title: appName,
          },
        },
      }),
      inspectorServer(),
    ],
    define: {
      __DESKTOP_TARGET__: JSON.stringify(desktopTarget),
    },
    resolve: {
      alias: {
        // Desktop builds use a trimmed route table; server builds keep the
        // complete route tree unchanged.
        '@/routes': path.resolve(
          __dirname,
          desktopTarget ? './src/routes.desktop.tsx' : './src/routes.tsx',
        ),
        // Mirror the backend's stub.go / *_ee.go split: OSS resolves the
        // logical seam to no-op stubs, while EE uses real src/ee files.
        // Desktop has no login/logout mutations; shared shell hooks use a
        // no-op seam so the login request module is not bundled.
        ...(desktopTarget
          ? {
              '@/hooks/use-login-request': path.resolve(
                __dirname,
                './src/hooks/desktop-session.ts',
              ),
            }
          : {}),
        '@/ee': path.resolve(__dirname, './src/ee-stub'),
        '@': path.resolve(__dirname, './src'),
        '@parent': path.resolve(__dirname, '../'),
      },
    },
    css: {
      modules: {
        localsConvention: 'camelCase',
      },
      postcss: './postcss.config.js',
      preprocessorOptions: {
        less: {
          javascriptEnabled: true,
          additionalData: `
            @import "@/less/variable.less";
            @import "@/less/mixins.less";
          `,
          modifyVars: {
            hack: `true; @import "@/less/index.less";`,
          },
        },
      },
    },
    server: {
      port: Number(env.PORT) || 9222,
      strictPort: false,
      hmr: {
        overlay: false,
      },
      proxy,
      // The pipeline/agent editor route is lazily imported and pulls in every
      // node and operator form, so a cold Vite dev server spends seconds
      // transforming that graph on the first card click. Warm the routes in the
      // background at startup so the editor opens without that stall.
      warmup: {
        clientFiles: [
          './src/pages/agent/layout.tsx',
          './src/pages/agent/index.tsx',
          './src/pages/agent/version-history/index.tsx',
          './src/pages/builtin-pipeline/index.tsx',
        ],
      },
    },
    assetsInclude: ['**/*.md'],
    base: env.VITE_BASE_URL,
    publicDir: 'public',
    cacheDir: './node_modules/.vite-cache',
    optimizeDeps: {
      include: [
        'react',
        'react-dom',
        'react-router',
        'axios',
        'lodash',
        'dayjs',
      ],
      exclude: [],
      force: false,
    },
    build: {
      outDir: 'dist',
      assetsDir: 'assets',
      assetsInlineLimit: 4096,
      experimentalMinChunkSize: 30 * 1024,
      chunkSizeWarningLimit: 1000,
      rollupOptions: {
        onwarn(warning, warn) {
          if (warning.code === 'EMPTY_BUNDLE') {
            return;
          }
          warn(warning);
        },
        output: {
          manualChunks(id) {
            // if (id.includes('src/components')) {
            //   return 'components';
            // }

            if (id.includes('src/locales/') && id.endsWith('.ts')) {
              const match = id.match(/src\/locales\/([^/]+)\.ts$/);
              if (match) {
                return `locale-${match[1]}`;
              }
            }

            if (id.includes('node_modules')) {
              if (id.includes('node_modules/d3')) {
                return 'd3';
              }
              if (id.includes('node_modules/ajv')) {
                return 'ajv';
              }
              if (id.includes('node_modules/@antv')) {
                return 'antv';
              }
              const name = id
                .toString()
                .split('node_modules/')[1]
                .split('/')[0]
                .toString();
              if (['lodash', 'dayjs', 'date-fns', 'axios'].includes(name)) {
                return 'utils';
              }
              if (['@xmldom', 'xmlbuilder '].includes(name)) {
                return 'xml-js';
              }
              return name;
            }
          },
          chunkFileNames: 'chunk/js/[name]-[hash].js',
          entryFileNames: 'entry/js/[name]-[hash].js',
          assetFileNames: 'assets/[ext]/[name]-[hash].[ext]',
        },
        plugins: [],
        treeshake: true,
      },
      minify: resolveMinify(env.VITE_MINIFY),
      terserOptions: {
        compress: {
          drop_console: true, // delete console
          drop_debugger: true, // delete debugger
          pure_funcs: ['console.log'],
        },
        mangle: {
          // properties: {
          //   regex: /^_/,
          // },
          properties: false,
        },
        format: {
          comments: false, // Delete comments
        },
      },
      sourcemap: env.VITE_BUILD_SOURCEMAP !== 'false',
      cssCodeSplit: true,
      target: 'es2020',
    },
    esbuild: {
      tsconfigRaw: {
        compilerOptions: {
          strict: false,
          noImplicitAny: false,
          skipLibCheck: true,
        },
      },
    },
    entries: ['./src/main.tsx'],
  };
});
