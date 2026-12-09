import assert from 'node:assert/strict';
import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { preview } from 'vite';

test('XLS preview negotiates lossless compression for WASM and numbered fonts', async (t) => {
  const outDir = await mkdtemp(path.join(tmpdir(), 'xls-viewer-http-'));
  t.after(() => rm(outDir, { recursive: true, force: true }));
  await mkdir(path.join(outDir, 'xls-viewer/fonts'), { recursive: true });
  const assets = ['xls-viewer/converter.wasm', 'xls-viewer/fonts/267'];
  const bytes = Buffer.alloc(8192, 42);
  for (const asset of assets) await writeFile(path.join(outDir, asset), bytes);

  const server = await preview({
    configFile: fileURLToPath(new URL('../vite.config.ts', import.meta.url)),
    build: { outDir },
    preview: { host: '127.0.0.1', port: 0 },
  });
  t.after(() => server.close());
  const { port } = server.httpServer.address();
  for (const asset of assets) {
    for (const encoding of ['gzip', 'identity']) {
      const response = await fetch(`http://127.0.0.1:${port}/${asset}`, {
        headers: { 'Accept-Encoding': encoding },
      });
      assert.equal(response.status, 200);
      assert.equal(
        response.headers.get('content-encoding') ?? 'identity',
        encoding,
      );
      assert.deepEqual(Buffer.from(await response.arrayBuffer()), bytes);
    }
  }
});
