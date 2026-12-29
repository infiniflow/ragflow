# Chunker golden parity fixtures

`golden/` holds the output the former Python implementation produced for every
case under `cases/`. The Python reference implementation and its capture script
have been removed, so these fixtures are **frozen**: `golden_parity_test.go`
still asserts that the Go chunker reproduces them, but there is no generator to
refresh them.

Chunking is deterministic — the same input always yields the same output — which
is what makes recorded baselines a valid oracle rather than a flaky snapshot.

## Layout

| Path | Contents |
|---|---|
| `cases/<id>.json` | Input fixture. |
| `golden/<id>.json` | What the former Python implementation produced for that case. |
| `known_diffs.json` | Accepted, documented divergences (see below). |
| `_manifest.json` | Historical capture provenance (commit, Python version, timestamp). |

The case filename stem must equal the `id` field; the Go test enforces this.

## Adding tests

Do not add cases here to cover new behavior. These fixtures exist only to prove
the Go port still matches the frozen Python baseline; new behavior belongs in a
normal Go unit test in the `chunker` package.

A committed case whose `golden/<id>.json` is missing fails the parity test on
purpose — an absent baseline is unverified, not skipped. Restore it from git
history; there is nothing to regenerate.

## known_diffs.json

A difference is either fixed or written down; the test never tolerates one
silently. Each rule carries:

| Field | Meaning |
|---|---|
| `id` | Stable rule name. |
| `tag` | `python_bug`, `go_bug`, `go_intentional`, or `unresolved`. |
| `kind` | Currently `extra_fields`, `chunk_count`, or `chunk_text`. |
| `applies_to` | Case-id patterns (`path.Match` globs, e.g. `token__*`, `*`). |
| `fields` | For `extra_fields`: the Go-only chunk keys this rule permits. |
| `reason` | Why the difference exists. |
| `permanent` | `true` if the difference is by design and will not be fixed. |
| `owner_fix_side` | Which side should change: `python`, `go`, or `tbd`. |
| `tracking` | Issue link. Required unless `permanent` is true. |

Field comparison is deliberately asymmetric:

- a key Python emitted that Go does not is **always** a failure — Go dropped data;
- a key Go emits that Python does not must be declared here, so every Go-only
  field is justified rather than assumed harmless.

The allowed set is derived per case rather than hardcoded, because it is not
constant across components: `TokenChunker` emits `tk_nums`/`id` while
`TitleChunker` emits only `id`.

Rules that name `owner_fix_side: "python"` can no longer be resolved on the
Python side, because that implementation is gone. Treat them as permanent unless
the Go side changes.

## No CGO required

The parity test is unit tier (no build tag) and passes under `CGO_ENABLED=0`.
The chunker's only native-backed file is `pdfcrop_cgo.go`, whose
`cropImageChunks` returns chunks untouched when the PDF engine is nil — which is
always the case here, since the harness passes no `*gorm.DB` and so no engine is
ever resolved. Skipping CGO therefore costs no coverage; the one field it cannot
populate is `ChunkDoc.Image`, a base64 preview.
