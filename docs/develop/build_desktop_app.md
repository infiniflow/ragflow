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
| Kvrocks | pebbis, served over loopback RESP |
| NATS | nats-server with JetStream, in-process |
| MinIO / S3 | versitygw POSIX gateway, in-process |
| Infinity | Infinity's embedded engine, linked into the binary |
| MySQL | SQLite, `metadata.db` in the data directory |

Every listener binds `127.0.0.1` on an ephemeral port. The engine archive is linked statically, so
a desktop binary is one file with no shared object to find at run time.

## Prerequisites

- Go and the C/C++ toolchain listed in [Launch Service from Source](./launch_ragflow_from_source.md),
  including the native static libraries from `uv run tools/scripts/download_dev_deps.py`.
- The C++ tokenizer library, built once with `bash build.sh --cpp`. `--desktop` links it but does
  not build it.
- Node.js 18 or later, or a prebuilt `web/dist` — see [Frontend bundle](#frontend-bundle).
- Rust with `cargo`, only when the engine has to be compiled from a checkout: see
  [Prepare Infinity's embedded engine](#prepare-infinitys-embedded-engine).
- `objcopy` (or `llvm-objcopy`) on Linux; macOS needs none.

## Prepare Infinity's embedded engine

The desktop binaries link Infinity's embedded engine — the `crates/embedded-ffi` static library of
the `rust_engine` workspace in [infiniflow/infinity](https://github.com/infiniflow/infinity). It is
built from source, never downloaded, so a checkout is the input.

`build.sh` looks for the engine in this order and stops at the first hit:

1. `RAGFLOW_INFINITY_EMBEDDED_LIB` — a pre-built static archive, used as is.
2. `$RAGFLOW_NATIVE_LIBS_DIR/infinity-embedded/lib/libinfinity_embedded.a` (default
   `~/ragflow-native-libs`) — a cache to pre-seed, e.g. from CI.
3. A source checkout: `RAGFLOW_INFINITY_DIR` first when it is set, then `../infinity`,
   `~/codebase/workspace/infinity`, `~/codebase/infinity`, `~/infinity`. A checkout that already
   holds a built archive wins over one that does not.

A checkout may be pointed at from any of these levels; all three resolve to the same workspace root:

```text
infinity/                     # repository root
infinity/rust_engine/         # workspace root
infinity/rust_engine/crates/embedded-ffi
```

### Build it from a checkout

Clone the repository next to this one, or anywhere and point `RAGFLOW_INFINITY_DIR` at it:

```bash
git clone https://github.com/infiniflow/infinity.git ../infinity
cd ../infinity && git checkout main
```

Nothing has to be installed for the build beyond Rust itself: `rust_engine/rust-toolchain.toml` pins
the nightly toolchain, and rustup fetches it on the first build. Compiling the workspace and its
dependencies takes several minutes and a large `target/` — tens of GB for a full workspace build.

Build and stage the engine on its own — this runs no Go build, and it is the fastest way to see
engine problems on their own:

```bash
bash build.sh --infinity
```

It runs `cargo build --release -p embedded-ffi` in the checkout and stages the resulting archive.
`--desktop` performs the same step, so it is only needed to prepare the engine ahead of time, or to
refresh it after updating the checkout.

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

Then either set `RAGFLOW_INFINITY_EMBEDDED_LIB` to the file's absolute path, or place it at
`$RAGFLOW_NATIVE_LIBS_DIR/infinity-embedded/lib/libinfinity_embedded.a` (default
`~/ragflow-native-libs/infinity-embedded/lib/`, the library name on Windows is
`infinity_embedded.lib`). Only a static archive is accepted — the engine is never loaded at run
time.

### Engine environment variables

| Variable | Effect |
| --- | --- |
| `RAGFLOW_INFINITY_DIR` | Checkout to build from: repository root, `rust_engine/`, or `crates/embedded-ffi`. |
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
- The bundled zstd (1.5.7, from parquet's `zstd-sys`) is renamed into the `infzstd_` namespace: the
  binary also gets zstd 1.4.5 through pebble's cgo build, and two copies sharing symbol names could
  each allocate a context the other compresses with.
- `rust_eh_personality`, which every Rust staticlib in the link defines, is renamed into
  `infengine_` on macOS, where the linker has no `--allow-multiple-definition`.

Each staged archive is about 190 MB and only the newest is kept.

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
next to the executable. `--desktop` links `bin/resource` to the tree it finds:

```bash
RAGFLOW_RESOURCE_DIR=/path/to/resource bash build.sh --desktop
```

Without `RAGFLOW_RESOURCE_DIR` it probes `resource/`, `../resource`, `../../resource`,
`bin/resource`, `~/.ragflow/resource`, `/usr/share/infinity/resource` for `rag/huqie.trie`. When
none matches, the build warns and prints the way to run the binaries with `RAGFLOW_DICT_PATH`
instead.

## Build

```bash
bash build.sh --cpp        # once: the tokenizer library --desktop links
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

`desktop/build.sh` builds the engine, stages the bundle inputs, and packages the platform artifact
(`.app`/`.dmg`, `.deb`, `.AppImage`, `.exe`) with Tauri:

```bash
cargo install tauri-cli --version "^2" --locked    # once
bash desktop/build.sh
```

`--no-engine` reuses the binaries already in `bin/`, and `--dev` runs `tauri dev` against them.

## Troubleshooting

| Symptom | Cause and fix |
| --- | --- |
| `no Infinity source checkout and no pre-built engine archive` | Nothing to build from. Clone the repository, set `RAGFLOW_INFINITY_DIR`, or provide `RAGFLOW_INFINITY_EMBEDDED_LIB`. |
| `could not execute process 'sccache'` | The checkout's pinned wrapper is not installed. `build.sh` warns and builds without it; install it with `cargo install sccache` for faster rebuilds. |
| `error: failed to run custom build command` inside the checkout | A missing system library of the Rust workspace (RocksDB builds from source). Reproduce with `cd <checkout> && cargo build --release -p embedded-ffi` and read the failing build script. |
| `cargo reported success but no engine library is in ...` | Cargo wrote to a different `CARGO_TARGET_DIR`. Unset it, or point `RAGFLOW_INFINITY_EMBEDDED_LIB` at the archive. |
| `no symbols needing a rename were found` | The engine archive's layout changed. The staging step renames zstd and personality symbols and refuses an archive it cannot separate; update `_infinity_rename_pairs` in `build.sh`. |
| `objcopy is required to prepare the static engine archive` | Install `binutils` (or `llvm-objcopy`) — Linux only. |
| Link fails on a missing tokenizer archive | Build it first: `bash build.sh --cpp`. |
