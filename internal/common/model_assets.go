//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package common

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// EnvModelAssetsDir points at a directory that plays the role of `deps/`:
// downloaded model assets stored in the HuggingFace repo layout, i.e.
// `<dir>/huggingface.co/<repo>/<file>` (plus loose files that are not HF repos, such as
// the cl100k BPE table). It is how a deployment keeps model assets outside the checkout -
// a mounted volume, a read-only image layer, or a shared cache - instead of relying on
// the working directory the process happens to have.
//
// The name is deliberately not embedding-specific: the layout is shared by every
// downloaded model asset (embedding tokenizers, DeepDoc weights, and whatever comes
// next), so any loader that reads `huggingface.co/<repo>/<file>` should consult
// ModelAssetCandidates rather than inventing its own variable.
const EnvModelAssetsDir = "MODEL_ASSETS_DIR"

// ModelAssetCandidates returns the paths to try, in priority order, for one asset when
// MODEL_ASSETS_DIR is set. `relative` is the shipped name - either
// "deps/huggingface.co/BAAI/bge-m3/sentencepiece.bpe.model" or a bare
// "cl100k_base.tiktoken" - and the candidates let an operator point at any of the three
// sensible roots:
//
//	<dir>/huggingface.co/<repo>/<file>   the deps-like root
//	<dir>/<repo>/<file>                  a huggingface.co-like root
//	<dir>/<file>                         a flat directory holding the files
//
// Returns nil when the variable is unset, leaving the caller's own search untouched.
func ModelAssetCandidates(relative string) []string {
	root := strings.TrimSpace(GetEnv(EnvModelAssetsDir))
	if root == "" {
		return nil
	}
	rel := strings.TrimPrefix(filepath.ToSlash(relative), "deps/")
	out := make([]string, 0, 3)
	seen := make(map[string]struct{}, 3)
	add := func(p string) {
		if _, dup := seen[p]; dup {
			return
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	add(filepath.Join(root, filepath.FromSlash(rel)))
	if rest, ok := strings.CutPrefix(rel, "huggingface.co/"); ok {
		add(filepath.Join(root, filepath.FromSlash(rest)))
		// The flat layout documented above, for an operator who kept the files
		// without their repo directories. It is last because a repo-shipped name
		// like tokenizer.json collides across repos, so the repo layouts win.
		add(filepath.Join(root, filepath.Base(rel)))
	} else {
		// A loose file (the cl100k table) has no repo directory: its root-level
		// candidate is the one already added above, so this cannot add a second.
		add(filepath.Join(root, filepath.Base(rel)))
	}
	return out
}

// DeepDocModelFiles is the single source of truth for the weights the
// in-process (Go) DeepDoc backend requires to serve. The Go backend consumes
// the FlatBuffer (.ort) serialization — the static ONNX Runtime build linked
// into the Go binary supports .ort only, not the protobuf .onnx format, so
// this slice must NOT re-add the .onnx names; it is the Go presence check,
// not a shared list.
// cmd/ resolves the model directory against it; the native analyzer validates
// file presence against it via HasModelFiles. Order is insignificant (callers
// do set-membership checks); keep it stable so logs and diffs stay readable.
//
// External consumers that re-list these names must stay in sync:
//   - deps/download_deps.py re-lists them as DEEPDOC_MODEL_FILES
//     (it fetches the files one by one, so it MUST be edited by hand when this
//     slice changes);
var DeepDocModelFiles = []string{
	"det.ort",
	"layout.ort",
	"tsr.ort",
	"rec.ort",
	"ocr.res",
}

// HasModelFiles reports whether dir contains every file listed in
// DeepDocModelFiles. It is the single presence check shared by the server
// (cmd/ragflow_server.go) and the in-process analyzer (infnative:
// NewAnalyzer / canServe); those call sites must not re-roll this loop.
func HasModelFiles(dir string) bool {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	for _, f := range DeepDocModelFiles {
		path := filepath.Join(absDir, f)
		if _, err = os.Stat(path); err != nil {
			Error(fmt.Sprintf("model file: %s not exists in directory: %s", f, absDir), err)
			return false
		}
	}
	return true
}

// DeepDocModelDir resolves the directory holding the in-process (Go) DeepDoc
// weights. It is the single source of truth shared by the DeepDoc server boot
// path and any runtime probe (e.g. the /system/doc-analyzers availability
// check) so the two never disagree about where the weights live.
//
// Resolution order:
//  1. the explicit DEEPDOC_MODEL_DIR env, when set;
//  2. the first MODEL_ASSETS_DIR candidate that actually contains the
//     required weights (see HasModelFiles / DeepDocModelFiles);
//  3. the directory a packaged app ships next to its executable — the only
//     layout that exists when the app is launched from Finder, which has no
//     useful working directory;
//  4. the repo-default internal/rag/res/deepdoc layout;
//  5. as a last resort the canonical default, so a missing-weights error
//     message points at the conventional location.
func DeepDocModelDir() string {
	if v := strings.TrimSpace(GetEnv(EnvDeepDocModelDir)); v != "" {
		return v
	}
	wd, _ := os.Getwd()
	candidates := append([]string(nil), ModelAssetCandidates("huggingface.co/InfiniFlow/deepdoc")...)
	candidates = append(candidates, packagedDeepDocModelDirs()...)
	candidates = append(candidates,
		filepath.Join(wd, "internal", "rag", "res", "deepdoc"),
		filepath.Join(wd, "huggingface.co", "InfiniFlow", "deepdoc"),
	)
	for _, c := range candidates {
		if HasModelFiles(c) {
			return c
		}
	}
	return filepath.Join(wd, "internal", "rag", "res", "deepdoc")
}

// packagedDeepDocModelDirs lists the model directories a packaged app ships,
// resolved from the executable: beside it on Windows and Linux, or two levels up
// inside a macOS bundle, where Contents/Resources/binaries/<engine> has the
// weights at Contents/Resources/deepdoc.
func packagedDeepDocModelDirs() []string {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	exeDir := filepath.Dir(exe)
	return []string{
		filepath.Join(exeDir, "deepdoc"),
		filepath.Join(exeDir, "..", "deepdoc"),
		filepath.Join(exeDir, "..", "..", "deepdoc"),
	}
}

// DeepDocORTVersion is the onnxruntime native release the in-process (Go)
// DeepDoc backend is built and tested against (e.g. "1.29.0"). It is ONE OF
// TWO raw version declarations that must stay equal (the other is
// ARG ORT_VERSION in Dockerfile) — NOT a single source of truth. The
// download URL and extracted dir name are built from those ORT_VERSION
// constants, not from this one. The Go binding
// (github.com/infiniflow/onnxruntime_go, the org mirror of yalue/onnxruntime_go)
// and the pip onnxruntime== pin must
// track this MINOR version: the binding uses its own release numbering
// (v1.29.0 <-> ORT 1.29.x) and is ABI-compatible with this native release on
// the same minor line. ONNX Runtime is linked statically (libonnxruntime.a),
// so there is no .so / SONAME at runtime.
//
// To bump ORT, the two Go-side native pins above must change together
// (drift breaks the static link or the runtime OrtGetApiBase lookup):
//   - DeepDocORTVersion (here, Go)
//   - ARG ORT_VERSION in Dockerfile
//
// The dev downloader tools/scripts/download_dev_deps.py carries its own copy of
// ORT_VERSION used only to fetch the matching infiniflow/ragflow-build release;
// build.sh no longer greps it, so the Docker build needs no extra COPY of the
// script. Keep all three (this, Dockerfile ARG, the downloader) on the same
// version when bumping.
//
// Separately, keep these on the same ORT minor line but version them
// independently of the Go native lib (see pyproject.toml / development.md):
//   - the onnxruntime== / onnxruntime-gpu== pins in pyproject.toml (Python side)
//   - the onnxruntime_go binding minor in go.mod.
const DeepDocORTVersion = "1.29.0"
