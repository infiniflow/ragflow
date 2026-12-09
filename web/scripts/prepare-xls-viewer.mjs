// Static spreadsheet viewer from ghcr.io/ranuts/document, source revision
// 63df4b1f8749fd867fcf7e3055613930f4b96a34. Keep its LICENSE and NOTICE.
import { createHash } from 'node:crypto';
import { execFileSync } from 'node:child_process';
import { createReadStream, createWriteStream } from 'node:fs';
import {
  access,
  appendFile,
  mkdtemp,
  mkdir,
  rename,
  rm,
  readFile,
  writeFile,
} from 'node:fs/promises';
import path from 'node:path';
import { pipeline } from 'node:stream/promises';
import { fileURLToPath } from 'node:url';
import { createGunzip } from 'node:zlib';

const digest =
  '7c70631bdb50303d1ce260a8f456c5e0f72dccab8dfd015ef8468fc6c6d47396';
const parent = fileURLToPath(new URL('../public/xls-viewer/', import.meta.url));
const destination = path.join(parent, digest.slice(0, 12) + '-xls-v6');
await mkdir(parent, { recursive: true });
if (
  await access(path.join(destination, 'editor.html')).then(
    () => true,
    () => false,
  )
)
  process.exit(0);
const work = await mkdtemp(path.join(parent, '.prepare-'));
try {
  const archive =
    process.env.RAGFLOW_XLS_VIEWER_ARCHIVE || path.join(work, 'layer.tar.gz');
  if (!process.env.RAGFLOW_XLS_VIEWER_ARCHIVE) {
    const curl = (args) =>
      execFileSync('curl', [
        '--fail',
        '--silent',
        '--show-error',
        '--location',
        '--retry',
        '2',
        ...args,
      ]);
    const { token } = JSON.parse(
      curl([
        'https://ghcr.io/token?scope=repository:ranuts/document:pull',
      ]).toString(),
    );
    curl([
      '-H',
      'Authorization: Bearer ' + token,
      'https://ghcr.io/v2/ranuts/document/blobs/sha256:' + digest,
      '-o',
      archive,
    ]);
  }
  const hash = createHash('sha256');
  for await (const chunk of createReadStream(archive)) hash.update(chunk);
  if (hash.digest('hex') !== digest)
    throw new Error('XLS viewer archive checksum mismatch');
  const assets = [
    'editor.html',
    'assets',
    'sdkjs/cell',
    'sdkjs/common',
    'web-apps/apps/api',
    'web-apps/apps/common',
    'web-apps/apps/spreadsheeteditor',
    'web-apps/vendor',
    'fonts',
    'libs',
    'ran-fonts',
    'icons',
    'theme-presentation.js',
    'ran-tokens.a23fa669.css',
    'app-tokens.css',
    'manifest.json',
    'licenses',
    'LICENSE',
    'NOTICE',
    'build-identity.json',
  ];
  execFileSync('tar', [
    '-xzf',
    archive,
    '-C',
    work,
    // The read-only spreadsheet preview has no local AI assistant.
    '--exclude=public/assets/wllama-*.wasm',
    '--exclude=public/assets/webllm.worker-*.js',
    '--exclude=public/assets/lib-Cw4o1Dpj.js', // WebLLM engine
    ...assets.map((name) => 'public/' + name),
  ]);

  const site = path.join(work, 'public');
  // Keep the grid, sheet navigation and zoom controls in the read-only preview.
  await appendFile(
    path.join(
      site,
      'web-apps/apps/spreadsheeteditor/main/resources/css/app.css',
    ),
    `
#app-title, #toolbar, #left-menu, #right-menu, #cell-editing-box,
#status-btn-addtab,
#statusbar .statusbar > :not(#status-tabs-scroll, #status-addtabs-box, #status-sheets-bar-box, #status-zoom-box) {
  display: none !important;
}
`,
  );
  // The standalone distribution assumes it owns the origin. Keep its worker
  // and attribution links under the viewer, and leave PWA registration to the host.
  const runtimePath = path.join(site, 'assets/document-BPzJXpdl.js');
  const editorPath = path.join(site, 'assets/editor-C6fLvRVo.js');
  const prefix = '/xls-viewer/' + path.basename(destination);
  let runtime = await readFile(runtimePath, 'utf8');
  for (const asset of [
    '/sdkjs/common/wasm/x2t/x2t.worker.js',
    '/LICENSE',
    '/NOTICE',
  ])
    runtime = runtime.replaceAll('`' + asset + '`', '`' + prefix + asset + '`');
  await writeFile(runtimePath, runtime.replaceAll('x2t.wasm.br', 'x2t.wasm'));
  const editor = await readFile(editorPath, 'utf8');
  await writeFile(
    editorPath,
    editor
      .replace(',`serviceWorker`in navigator){', ',false){')
      .replace('en=Jt(),tn=()=>en.toggle()', 'tn=()=>{}'),
  );
  // Static servers infer Brotli encoding from .br. Publish the decoded module
  // with its real extension in both the worker and main-thread load paths.
  const wasmDir = path.join(site, 'sdkjs/common/wasm/x2t');
  for (const name of ['x2t.worker.js', 'x2t_helper.js']) {
    const file = path.join(wasmDir, name);
    const script = await readFile(file, 'utf8');
    await writeFile(file, script.replaceAll('x2t.wasm.br', 'x2t.wasm'));
  }
  const wasm = path.join(wasmDir, 'x2t.wasm');
  await pipeline(
    createReadStream(wasm + '.br'),
    createGunzip(),
    createWriteStream(wasm),
  );
  await rm(wasm + '.br');
  try {
    await rename(site, destination);
  } catch (error) {
    if (!['EEXIST', 'ENOTEMPTY'].includes(error.code)) throw error;
    await access(path.join(destination, 'editor.html'));
  }
} finally {
  await rm(work, { recursive: true, force: true });
}
