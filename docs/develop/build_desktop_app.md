---
sidebar_position: 5
title: Build the Desktop Binaries
sidebar_label: Build the Desktop Binaries
slug: /build_desktop_app
sidebar_custom_props: {
  categoryIcon: LucideMonitor
}
---

# Build the Desktop Binaries

`bash build.sh --desktop` builds `bin/ragflow-desktop` and `bin/ragflow-desktop-cli`: the same
server and CLI entry points as the deployed build, compiled with the `desktop` build tag so every
external backend runs inside the process.

| Deployed build | Desktop build |
| --- | --- |
| Kvrocks | ratis (Badger-backed), served over loopback RESP |
| NATS | nats-server with JetStream, in-process |
| MinIO / S3 | versitygw POSIX gateway, in-process |
| Infinity | Infinity's embedded engine, linked into the binary |
| MySQL | SQLite, `metadata.db` in the data directory |

Every listener binds `127.0.0.1` on an ephemeral port. The engine archive is linked statically, so
a desktop binary is one file with no shared object to find at run time.

These binaries are inputs to the installable app: macOS `.app`/`.dmg`, Linux `.deb`/AppImage, and a
Windows NSIS installer. To build the package for a platform, see [Package the app](#package-the-app).

## Prerequisites

- Go 1.27 or later, a cgo toolchain (with LLD 20 and `binutils` on Linux), and the native static
  libraries from `uv run tools/scripts/download_dev_deps.py` — the same prerequisites as
  [Launch Service from Source](./launch_ragflow_from_source.md). On Linux and macOS RAGFlow's
  analyzer, including the tokenizer, is the Rust `librag_analyzer.a` from the `infinity-dev`
  package below.
- `uv`, which downloads the pinned `infinity-dev` package on Linux and macOS when the cache lacks it.
- Node.js 18 or later, or a prebuilt `web/dist` — see [Frontend bundle](#frontend-bundle).
- Rust with `cargo` to package the app with Tauri, and to build the engine from a source checkout:
  see [Prepare Infinity's embedded engine](#prepare-infinitys-embedded-engine). With the
  `infinity-dev` package in place, the bare `--desktop` binaries need no Rust.
- Tauri CLI and the platform's WebView / packaging packages when building the installable app —
  see [Package the app](#package-the-app).
- `objcopy` (or `llvm-objcopy`) on Linux; macOS needs none.

## Prepare Infinity's embedded engine

The desktop binaries link Infinity's embedded engine — the `crates/embedded-ffi` static library of
the `rust_engine` workspace in [infiniflow/infinity](https://github.com/infiniflow/infinity). The
link is always static, so a desktop binary loads no shared object at run time.

### From the pinned `infinity-dev` package (Linux and macOS)

On Linux and macOS the engine comes from the pinned `infinity-dev` release package, the same
package that supplies `librag_analyzer.a` — the Rust analyzer and tokenizer the Go binary links.
`build.sh` ensures the package with
`uv run tools/scripts/download_dev_deps.py --infinity-only <tag> --target-os <os> --target-arch
<arch>` when any of its files is missing, and caches it under:

```text
$RAGFLOW_NATIVE_LIBS_DIR/infinity-embedded/<version>/<os>-<arch>/usr/
├── lib/libinfinity_embedded.a
├── lib/librag_analyzer.a
├── include/infinity/...
└── share/infinity-dev/resource/   # analyzer dictionaries; becomes RAGFLOW_RESOURCE_DIR
```

The version is `RAGFLOW_INFINITY_VERSION` when set, otherwise the tag from
`infinity_release_tag` in `tools/scripts/native_lib_version.sh`. Nothing has to be checked out and
no Rust toolchain is needed for this path. The package targets x86-64-v3 (AVX2 and FMA3) on Linux
x86_64 and Apple Silicon on macOS — there is no Intel macOS package. Because `librag_analyzer.a`
comes from the same package, it is required even when the engine itself is built from a source
checkout.

`build.sh` resolves the engine in this order and stops at the first hit:

1. `RAGFLOW_INFINITY_EMBEDDED_LIB` — a pre-built static archive, used as is.
2. On Linux and macOS with `RAGFLOW_INFINITY_DIR` unset: the `infinity-dev` package above.
3. On Windows: `$RAGFLOW_NATIVE_LIBS_DIR/infinity-embedded/lib` — a pre-seeded archive; Windows
   has no `infinity-dev` package.
4. A source checkout: `RAGFLOW_INFINITY_DIR` when set, then `../infinity`,
   `~/codebase/workspace/infinity`, `~/codebase/infinity`, `~/infinity`, compiled with cargo.

Stage the resolved archive on its own — this runs no Go build, and it is the fastest way to see
engine problems:

```bash
bash build.sh --infinity
```

Without overrides on Linux or macOS it downloads the `infinity-dev` package when missing and stages
its `libinfinity_embedded.a`; with `RAGFLOW_INFINITY_DIR` it runs
`cargo build --release -p embedded-ffi` in the checkout and stages the result. `--desktop`
performs the same step, so the command is only needed to prepare the engine ahead of time, or to
refresh it after changing the checkout or the pinned version.

### Build it from a checkout

Set `RAGFLOW_INFINITY_DIR` to build the engine from source instead of the `infinity-dev` package,
or when no package exists (Windows). Clone the repository next to this one, or anywhere and point
`RAGFLOW_INFINITY_DIR` at it:

```bash
git clone https://github.com/infiniflow/infinity.git ../infinity
cd ../infinity && git checkout main
```

A checkout may be pointed at from any of these levels; all three resolve to the same workspace root:

```text
infinity/                     # repository root
infinity/rust_engine/         # workspace root
infinity/rust_engine/crates/embedded-ffi
```

Nothing has to be installed for the build beyond Rust itself: `rust_engine/rust-toolchain.toml` pins
the nightly toolchain, and rustup fetches it on the first build. Compiling the workspace and its
dependencies takes several minutes and a large `target/` — tens of GB for a full workspace build.
A checkout that already holds `target/release/libinfinity_embedded.a` wins over one that does not
when the paths above are probed; on Windows the cargo target defaults to `x86_64-pc-windows-gnu`
so the archive matches the MinGW cgo link.

The checkout pins `sccache` as its `rustc-wrapper` in `.cargo/config.toml`. Cargo has no fallback
for a wrapper it cannot execute, so a host without `sccache` would fail before compiling anything.
`build.sh` therefore warns and builds without the wrapper; install it for faster rebuilds:

```bash
cargo install sccache
```

### Build it elsewhere and import the archive

A host that should not clone or compile the workspace can take the archive from a machine that did:

```bash
# on the build host
cd infinity/rust_engine && cargo build --release -p embedded-ffi
# copy target/release/libinfinity_embedded.<a|lib>
```

Then set `RAGFLOW_INFINITY_EMBEDDED_LIB` to the file's absolute path. On Windows it can also be
placed at `$RAGFLOW_NATIVE_LIBS_DIR/infinity-embedded/lib/libinfinity_embedded.lib`. On Linux and
macOS a pre-seeded archive belongs in the versioned `infinity-dev` package directory above, next
to the package's other files; a cache missing any of them triggers the download. Only a static
archive is accepted — the engine is never loaded at run time.

### Engine environment variables

| Variable | Effect |
| --- | --- |
| `RAGFLOW_INFINITY_VERSION` | `infinity-dev` release tag (Linux/macOS), e.g. `v0.7.6-dev4`. Defaults to the tag in `tools/scripts/native_lib_version.sh`. |
| `RAGFLOW_INFINITY_DIR` | Checkout to build from: repository root, `rust_engine/`, or `crates/embedded-ffi`. Setting it selects the source path on Linux/macOS. |
| `RAGFLOW_INFINITY_EMBEDDED_LIB` | Pre-built `libinfinity_embedded.a`. Wins over everything and skips both discovery and the build. |
| `RAGFLOW_INFINITY_SKIP_BUILD=1` | Never invoke cargo; reuse the archive already in the checkout's `target/release`. Fails when there is none. |
| `RAGFLOW_INFINITY_CARGO_JOBS` | `cargo --jobs`; defaults to the CPU count. |
| `RAGFLOW_INFINITY_CARGO_TARGET` | Cargo target triple. Defaults to the host; Windows builds force `x86_64-pc-windows-gnu` so the archive matches the MinGW cgo link. |
| `RAGFLOW_NATIVE_LIBS_DIR` | Root of the native-library cache, `~/ragflow-native-libs` by default. |

### What staging does

Whatever is resolved is copied into `.cache/infinity-embedded/`, and the path of that copy — not of
the original — is what the Go link consumes:

```text
.cache/infinity-embedded/
├── libinfinity_embedded.a        # stable symlink, for humans and tools
└── static-v5-<size>-<mtime>/     # keyed by the source archive: one is kept
    ├── libinfinity_embedded.a
    └── rename.map
```

The keyed path is deliberate: Go keys its final link on the flag string and does not hash the
libraries it names, so a stable path would let a rebuilt engine reuse the previously linked binary
from the build cache.

The copy is not a plain `cp`:

- On Linux the LLVM sections a Rust staticlib carries (`.llvmbc`, `.llvmcmd`,
  `.linker-options`) are removed, because Go refuses an archive that still has them. This is what
  needs `objcopy`.
- The bundled zstd (1.5.7, from parquet's `zstd-sys`) is renamed into the `infzstd_` namespace so
  the engine keeps calling its own copy even if another library in the link brings a C zstd.
- `rust_eh_personality`, which every Rust staticlib in the link defines, is renamed into
  `infengine_` on macOS, where the linker has no `--allow-multiple-definition`.

Each staged archive is about 190 MB and only the newest is kept.

The analyzer archive `librag_analyzer.a` (Linux and macOS, always from the `infinity-dev` package)
is staged under `.cache/infinity-analyzer/<version>/<os>-<arch>/`. On Linux the build strips
its LLVM sections. On macOS the packaged analyzer and engine share the same Rust standard
library, so both use `infengine_rust_eh_personality`. With a custom engine the analyzer keeps
its own `infanalyzer_rust_eh_personality`. The cache key includes `infengine_` for the shared
case so switching engines cannot reuse an analyzer staged with the other name.

## Frontend bundle

The desktop binary embeds the frontend and serves it from `--ui`. `--desktop` copies `web/dist` into
`internal/webui/dist` and runs `cd web && npm run build` when the bundle is missing (Node 18+
required, `RAGFLOW_NODE` pins a specific binary). Build it yourself to skip that, and note that
`RAGFLOW_SKIP_WEB=1` turns a missing bundle into an error instead of a build:

```bash
cd web && npm run build && cd ..
```

## Analyzer resources

The engine loads analyzer dictionaries (OpenCC, WordNet, spaCy models, CJK resources) from a tree
next to the executable. On Linux and macOS `build.sh` uses the tree shipped in the `infinity-dev`
package (`.../usr/share/infinity-dev/resource`) by setting `RAGFLOW_RESOURCE_DIR` when it is unset,
so the package's `rag/huqie.trie`, OpenCC and WordNet files are used without extra setup. Override
it with:

```bash
RAGFLOW_RESOURCE_DIR=/path/to/resource bash build.sh --desktop
```

The build links `bin/resource` to the tree it finds. Without `RAGFLOW_RESOURCE_DIR` it probes
`resource/`, `../resource`, `../../resource`, `bin/resource`, `~/.ragflow/resource`,
`/usr/share/infinity/resource` for `rag/huqie.trie`. When none matches, the build warns and prints
the way to run the binaries with `RAGFLOW_DICT_PATH` instead.

## Build

```bash
bash build.sh --desktop
```

A successful run ends with:

```text
=== Desktop build completed successfully! ===
Binary: .../bin/ragflow-desktop, .../bin/ragflow-desktop-cli
```

## Run

```bash
./bin/ragflow-desktop --ui
```

`--data-dir` defaults to `RAGFLOW_DESKTOP_DATA_DIR`, then the working directory saved in the desktop
settings file, then `~/.ragflow`; every backend keeps a subdirectory there, with the metadata store
in `metadata.db`. `--ui` serves the embedded frontend on a loopback port and prints its URL;
`--ui-ready-file` publishes that URL to a file, which is how the window shell in `desktop/` finds it.

### Working directory (desktop only)

The working directory can be changed in the app: **Settings → Preferences → Working directory**.
Saving only records the choice — the running process keeps the directory it opened, because SQLite,
the object store, the cache and the logs are bound at start-up — and the next start uses the new one.
Saving the same value shows nothing to do; saving a fresh path starts an empty data directory (the
old one is left untouched, no migration).

- Stored in `<platform config dir>/ragflow-desktop/settings.json` (`~/Library/Application Support` on
  macOS, `$XDG_CONFIG_HOME` or `~/.config` on Linux, `%AppData%` on Windows), so it can name a
  directory that does not exist yet. The window shell passes `--settings-file` so both halves read
  and write one path.
- Served by `GET/PUT /api/v1/system/desktop-settings` (`desktop` build only; the deployed server has
  neither the route nor the capability flag). `GET /api/v1/capabilities` reports `desktop: true`
  there, which is what the settings page uses to show the block at all.
- A first packaged launch seeds the file with the directory the app already used, so upgrading never
  relocates an existing index. A direct `./bin/ragflow-desktop` launch defaults to `~/.ragflow`; if an
  older `~/.ragflow/desktop/metadata.db` is present the startup log says so, and that directory can be
  selected in Preferences to keep using it.

`./bin/ragflow-desktop --help` lists the remaining options (`--settings-file` exists only in this
build).

## Package the app

`desktop/build.sh` turns the desktop binaries into the platform installer / app bundle. It rebuilds
the engine (`bash build.sh --desktop`), updates the icon set, stages the bundle inputs, then runs
`cargo tauri build` with the platform config:

| Platform | Config merged by Tauri | Targets | Artifacts under `desktop/src-tauri/target/release/bundle/` |
| --- | --- | --- | --- |
| macOS | `tauri.macos.conf.json` | `app`, `dmg` | `macos/*.app`, `dmg/*.dmg` |
| Linux | `tauri.linux.conf.json` | `deb`, `appimage` | `deb/*.deb`, `appimage/*.AppImage` |
| Windows | `tauri.windows.conf.json` | `nsis` | `nsis/*.exe` |

Each platform config bundles the staged sidecar (`binaries/ragflow-desktop`, on Windows with
`office_oxide.dll`, `onnxruntime.dll`, `pdfium.dll` and `librag_tokenizer_c_api.dll` beside it),
`resource/`, `conf/`, `deepdoc/` and `deps/`. `desktop/build.sh` prints the size and path of every
artifact it produced.

### Common steps

On every platform the packaging run needs the desktop build prerequisites above plus:

- `cargo install tauri-cli --version "^2" --locked` — the Tauri CLI, installed once.
- `uv run tools/scripts/download_dev_deps.py` — populates `internal/rag/res/deepdoc/` (the `.ort`
  models and `ocr.res`) and `deps/` (the cl100k table and embedding tokenizer assets) that
  `desktop/stage-resources.sh` copies into the bundle, and the native static libraries for the
  engine. A missing `deepdoc/` or `deps/` makes the packaged app unusable at start-up.

Then from the repository root:

```bash
bash desktop/build.sh
```

Options of `desktop/build.sh`:

- `--no-engine` reuses `bin/ragflow-desktop` as is instead of rebuilding it. Use it after
  `build.sh --desktop` when only the bundle changed.
- `--dev` runs `cargo tauri dev` instead of packaging, with `bin/ragflow-desktop` and
  `bin/resource` exported for the dev window.
- `--icons` only regenerates `desktop/src-tauri/icons/` from `desktop/app-icon.png`.
- Any other argument is forwarded to `cargo tauri build`, for example `--bundles app` to build
  only the macOS `.app`, or `--bundles dmg`.

`RAGFLOW_DESKTOP_BINARY` overrides which engine binary `desktop/stage-sidecar.sh` copies into
`src-tauri/binaries/`. `RAGFLOW_RESOURCE_DIR` picks the analyzer tree to stage, and
`RAGFLOW_RESOURCE_INCLUDE` widens the staged subset (default `rag wordnet opencc`; add `jieba`,
`ik`, `mecab` or `spacy` only if the build needs those analyzers).

### macOS (Apple Silicon)

Prerequisites: Xcode Command Line Tools (clang, `make`, `hdiutil`) and Rust; no other system
packages. The macOS package is Apple Silicon only, because the `infinity-dev` package does not
exist for Intel macOS.

```bash
cargo install tauri-cli --version "^2" --locked
uv run tools/scripts/download_dev_deps.py
bash desktop/build.sh
```

The run produces `desktop/src-tauri/target/release/bundle/macos/RAGFlow.app` and
`desktop/src-tauri/target/release/bundle/dmg/RAGFlow_<version>_aarch64.dmg` (version from
`desktop/src-tauri/tauri.conf.json`, currently `0.1.0`). The bundle is unsigned, so a copy
downloaded elsewhere is blocked by Gatekeeper until it is allowed in System Settings or stripped
of the quarantine attribute (`xattr -dr com.apple.quarantine RAGFlow.app`).

### Linux

Tauri needs the WebKitGTK development packages and the AppImage tooling; on Debian/Ubuntu:

```bash
sudo apt install -y libwebkit2gtk-4.1-dev build-essential curl wget file libxdo-dev \
  libssl-dev libayatana-appindicator3-dev librsvg2-dev
cargo install tauri-cli --version "^2" --locked
uv run tools/scripts/download_dev_deps.py
bash desktop/build.sh
```

The run produces `bundle/deb/*.deb` and `bundle/appimage/*.AppImage` for the host architecture
(x86_64 or aarch64). AppImage packaging needs the AppImage type-2 runtime, which `appimagetool`
otherwise downloads from GitHub on every build. `desktop/build.sh` caches it in
`${XDG_CACHE_HOME:-$HOME/.cache}/ragflow-desktop/runtime-<arch>`, fetching it once or lifting it
from the `linuxdeploy-*-<arch>.AppImage` the Tauri CLI already caches, and passes it through
`LDAI_RUNTIME_FILE`. For an offline build, pre-seed that file or set `LDAI_RUNTIME_FILE` yourself;
the Tauri CLI's `linuxdeploy` AppImage and plugins still have to be cached in `~/.cache/tauri`.

### Windows (NSIS installer)

Run from Git Bash (or an MSYS2 MinGW64 shell): every build script in this repository is bash.
Prerequisites besides the common steps: Go with MinGW-w64 (GCC, whose binutils supply the
`objcopy` and `nm` the engine staging uses) for cgo, Rust (with the `x86_64-pc-windows-gnu` target
when the Infinity engine is built from a source checkout), CMake for the tokenizer DLL, `uv`, and
Node.js 18+ for the frontend. Tauri's NSIS installer installs the WebView2 runtime on the target
when it is missing (its default mode downloads the bootstrapper during installation).

The engine for Windows has no `infinity-dev` package: use a pre-built
`$RAGFLOW_NATIVE_LIBS_DIR/infinity-embedded/lib/infinity_embedded.lib` or a source checkout via
`RAGFLOW_INFINITY_DIR` (see [Prepare Infinity's embedded engine](#prepare-infinitys-embedded-engine)).

```bash
cargo install tauri-cli --version "^2" --locked
uv run tools/scripts/download_dev_deps.py
bash desktop/build.sh
```

The run produces `desktop/src-tauri/target/release/bundle/nsis/*.exe`. `build.sh --desktop` stages
`office_oxide.dll`, `pdfium.dll` and `onnxruntime.dll` next to `bin/ragflow-desktop.exe`;
`desktop/stage-sidecar.sh` copies every DLL beside the binary, together with
`librag_tokenizer_c_api.dll` (written to `bin/` by the Windows tokenizer build), into
`src-tauri/binaries/`, which is what Tauri bundles beside the sidecar. Tauri downloads the NSIS
toolchain on the first packaging run, so that run needs network access.

## Troubleshooting

| Symptom | Cause and fix |
| --- | --- |
| `no Infinity source checkout and no pre-built engine archive` | Nothing to build from. Set `RAGFLOW_INFINITY_VERSION` (Linux/macOS `infinity-dev` package), `RAGFLOW_INFINITY_DIR`, or `RAGFLOW_INFINITY_EMBEDDED_LIB`. |
| `Error: infinity-dev supports Apple Silicon on macOS. There is no Intel macOS package.` | The `infinity-dev` release is Apple Silicon only on macOS. Build on Apple Silicon or Linux, or set `RAGFLOW_INFINITY_DIR` / `RAGFLOW_INFINITY_EMBEDDED_LIB` for a source/prebuilt engine. |
| `Error: invalid RAGFLOW_INFINITY_VERSION '...'` | Pin a full release tag such as `v0.7.6-dev4`, or unset it to use the tag in `tools/scripts/native_lib_version.sh`. |
| `uv: command not found` while fetching `infinity-dev` | Install `uv`, pre-seed `$RAGFLOW_NATIVE_LIBS_DIR/infinity-embedded/<version>/<os>-<arch>/usr`, or set `RAGFLOW_INFINITY_EMBEDDED_LIB`. |
| `could not execute process 'sccache'` | The checkout's pinned wrapper is not installed. `build.sh` warns and builds without it; install it with `cargo install sccache` for faster rebuilds. |
| `error: failed to run custom build command` inside the checkout | A missing system library of the Rust workspace (RocksDB builds from source). Reproduce with `cd <checkout> && cargo build --release -p embedded-ffi` and read the failing build script. |
| `cargo reported success but no engine library is in ...` | Cargo wrote to a different `CARGO_TARGET_DIR`. Unset it, or point `RAGFLOW_INFINITY_EMBEDDED_LIB` at the archive. |
| `no symbols needing a rename were found` | The engine archive's layout changed. The staging step renames zstd and personality symbols and refuses an archive it cannot separate; update `_infinity_rename_pairs` in `build.sh`. |
| `objcopy is required to prepare the static engine archive` | Install `binutils` (or `llvm-objcopy`) — Linux only. |
| `tauri-cli is missing` | Install it once: `cargo install tauri-cli --version "^2" --locked`. |
| `stage-sidecar: the engine binary is missing` | Run `bash build.sh --desktop` first (or drop `--no-engine`), or point `RAGFLOW_DESKTOP_BINARY` at an existing `ragflow-desktop` binary. |
| `stage-resources: no analyzer resource tree found` | Let `build.sh --desktop` provide `bin/resource` (from `infinity-dev` on Linux/macOS, or from a checkout), set `RAGFLOW_RESOURCE_DIR`, or clone the resource tree into `./resource`. |
