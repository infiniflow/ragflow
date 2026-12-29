#!/usr/bin/env python3

# PEP 723 metadata
# /// script
# requires-python = ">=3.10"
# dependencies = [
#   "requests",
#   "huggingface-hub",
#   "pysocks",   # SOCKS5 proxy support for requests
#   "socksio",   # SOCKS5 proxy support for huggingface_hub's httpx client
# ]
# ///

# Download the native static libraries the Go build links (pdfium / pdf_oxide /
# office_oxide / onnxruntime / Infinity) and unpack them into ~/ragflow-native-libs, so
# build.sh can compile the Go server without network access.
#
# This is the LOCAL-DEV one-stop: it also fetches the runtime resources the Go
# server needs to actually RUN, parse documents and count tokens (the cl100k
# BPE table, the DeepDoc `.ort` weights for the in-process PDF/table backend,
# and the embedding tokenizer assets). Run it ONCE and the local environment is
# ready — you do NOT also need download_deps.py for local development.
#
# The image-facing counterpart deps/download_deps.py fetches the same
# runtime resources and skips the native `.a` files, because the build stage bakes
# those into the server binary. Both scripts land the shared runtime resources
# at the SAME paths, so running one after the other never re-downloads an
# already-present asset.
#
# All version numbers and URLs are defined in the block below; bump a version
# there, not at the call sites.
#
# Typical workflow:
#
#   uv run tools/scripts/download_dev_deps.py
#
# Behind the GFW, route GitHub release downloads through a mirror with
# --china-mirrors (or export GH_PROXY=https://gh-proxy.com/).
#
# Platform support
# ----------------
# The native static libraries are downloaded for the *target* platform by
# default. The target GOOS/GOARCH is detected from the host `uname`; override it
# with RAGFLOW_TARGET_OS / RAGFLOW_TARGET_ARCH (or --target-os / --target-arch)
# when baking a cross-platform environment or when the host's reported arch is
# wrong.
#
#   linux/amd64   -> native-linux-x86_64 / pdfium-linux-x64 / ... / onnxruntime-v{VER}-linux-x86_64
#   linux/arm64   -> native-linux-aarch64 / pdfium-linux-arm64 / ... / onnxruntime-v{VER}-linux-aarch64
#   darwin/amd64  -> native-macos-x86_64 / pdfium-mac-x64 / ... / onnxruntime-v{VER}-osx-universal
#   darwin/arm64  -> native-macos-aarch64 / pdfium-mac-arm64 / ... / onnxruntime-v{VER}-osx-arm64
#
# The in-process (Go) DeepDoc backend statically links ONNX Runtime; the
# symlink-free `dlopen(NULL)` resolution means no `.so`/`.dylib` ships at
# runtime.

import argparse
import contextlib
import hashlib
import os
import platform
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import zipfile

import requests

# ── Dependency versions & URLs (edit here) ────────────────────────────────
# The native-library VERSIONS are NOT hardcoded in this script. They are derived
# from a single source of truth so build.sh and this downloader can never drift:
#   - office_oxide / pdf_oxide  -> go.mod (go_module_version, below)
#   - ORT                       -> internal/common/model_assets.go DeepDocORTVersion
#                                  (deepdoc_ort_version, below)
#   - pdfium / Infinity         -> tools/scripts/native_lib_version.sh
#                                  pdfium_static_version (a shared const; pdfium
#                                  is not a Go module so go.mod does not apply)
# ORT_VERSION / PDFIUM_VERSION are bound to those derivations right after
# REPO_ROOT is resolved (see the block following _repo_root()), so bumping a
# version touches exactly one place upstream.

# ONNX Runtime (statically linked into the Go in-process DeepDoc backend).
#
# Source of the native static archives: infiniflow/ragflow-build (our own
# ORT-only minimal build), NOT the third-party csukuangfj/onnxruntime-libs
# account. The release tag is `ORT_RELEASE_TAG` (see below; currently
# onnxruntime-v1.29.0-patch2) and it publishes one asset per target:
# `onnxruntime-v{ORT_VERSION}-<target>.zip` (see ort_target). The archive is
# occasionally re-issued under this SAME tag/asset name with
# patched content (e.g. the build that exports SessionGetInitializer*); the
# downloader detects that via a `{asset}.sha256` sidecar and
# re-downloads/re-extracts, so a stale local copy never silently lingers.

# Release tag on infiniflow/ragflow-build. v1.29.0's Linux x86_64 minimal build
# reduced operators to required_operators.config, which omitted Clip@13 — so
# Clip(opset 13) models (e.g. the DeepDoc rec/tsr weights) failed to load with
# "Could not find an implementation for Clip(13)". onnxruntime-v1.29.0-patch2
# re-adds Clip to the ai.onnx;13 allow list and rebuilds. Its asset name,
# extracted dir and normalized dir all keep the bare version, so ONLY the
# release tag changes here (revert to onnxruntime-v{ORT_VERSION} once a stock
# build ships Clip@13).
ORT_RELEASE_TAG = "onnxruntime-v1.29.0-patch2"

# pdf_oxide go-ffi release. The bare module version is derived from go.mod at
# download/extract time (see pdf_oxide_url / the extraction block below) via
# go_module_version(), so there is no second hardcoded copy to drift from what
# the Go build actually links (mirrors office_oxide).

# pdfium release, as the numeric build number after "chromium%2F" (the "v" and
# the URL-encoded slash are added by pdfium_url). Its bare value is bound to
# pdfium_static_version(REPO_ROOT) below (the single shared const, since pdfium
# is not a Go module).


def host_platform(target_os=None, target_arch=None):
    """Return (goos, goarch) for the build target.

    Defaults to the host machine, overridable via the RAGFLOW_TARGET_OS /
    RAGFLOW_TARGET_ARCH environment variables or the explicit arguments (the
    --target-os / --target-arch CLI flags) so a cross-platform environment can
    be baked for a foreign arch.
    """
    raw_os = target_os or os.environ.get("RAGFLOW_TARGET_OS")
    raw_arch = target_arch or os.environ.get("RAGFLOW_TARGET_ARCH")
    if not raw_os:
        raw_os = platform.system()  # "Linux" / "Darwin" / ...
    if not raw_arch:
        raw_arch = platform.machine().lower()  # x86_64 / arm64 / aarch64 / ...

    # Normalize the same aliases build.sh's detect_target_platform accepts, so
    # `RAGFLOW_TARGET_OS=Linux RAGFLOW_TARGET_ARCH=x86_64` (valid for build.sh)
    # does not raise KeyError when indexing the per-platform asset maps below.
    goos = {"linux": "linux", "darwin": "darwin"}.get(raw_os.lower())
    if goos is None:
        raise SystemExit(f"Unsupported target OS={raw_os!r}; expected linux or darwin (aliases Linux/Darwin also accepted).")
    goarch = {"amd64": "amd64", "x86_64": "amd64", "arm64": "arm64", "aarch64": "arm64"}.get(raw_arch.lower())
    if goarch is None:
        raise SystemExit(f"Unsupported target arch={raw_arch!r}; expected amd64 or arm64 (aliases x86_64/aarch64 also accepted).")
    return goos, goarch


# Per-(goos, goarch) release asset filenames. The tarballs extract flat into
# `~/ragflow-native-libs/<lib>/` with a platform-independent internal layout
# (office_oxide: lib/liboffice_oxide.a + include/office_oxide_c/; pdfium:
# lib/libpdfium.a; pdf_oxide: lib/<platform_subdir>/libpdf_oxide.a +
# include/), so build.sh resolves the same paths on every platform.
OFFICE_OXIDE_ASSETS = {
    ("linux", "amd64"): "native-linux-x86_64.tar.gz",
    ("linux", "arm64"): "native-linux-aarch64.tar.gz",
    ("darwin", "amd64"): "native-macos-x86_64.tar.gz",
    ("darwin", "arm64"): "native-macos-aarch64.tar.gz",
}
PDFIUM_STATIC_ASSETS = {
    ("linux", "amd64"): "pdfium-linux-x64-static.tgz",
    ("linux", "arm64"): "pdfium-linux-arm64-static.tgz",
    ("darwin", "amd64"): "pdfium-mac-x64-static.tgz",
    ("darwin", "arm64"): "pdfium-mac-arm64-static.tgz",
}
PDF_OXIDE_ASSETS = {
    ("linux", "amd64"): "pdf_oxide-go-ffi-linux-amd64.tar.gz",
    ("linux", "arm64"): "pdf_oxide-go-ffi-linux-arm64.tar.gz",
    ("darwin", "amd64"): "pdf_oxide-go-ffi-darwin-amd64.tar.gz",
    ("darwin", "arm64"): "pdf_oxide-go-ffi-darwin-arm64.tar.gz",
}


GH_PROXY_URL = "https://gh-proxy.com/"


def gh_proxy() -> str:
    """Return the supported GitHub proxy prefix, rejecting arbitrary hosts."""
    proxy = (os.environ.get("GH_PROXY") or "").strip()
    if not proxy:
        return ""
    if proxy.rstrip("/") != GH_PROXY_URL.rstrip("/"):
        raise RuntimeError(f"GH_PROXY must be empty or {GH_PROXY_URL!r}")
    return GH_PROXY_URL


def go_module_version(module: str, repo_root: str) -> str:
    """Read a Go module's pinned version (the "vX.Y.Z" after its require line)
    from `repo_root`/go.mod. Raises RuntimeError when go.mod or the module is
    missing — the caller cannot link the right library without it."""
    go_mod = os.path.join(repo_root, "go.mod")
    if not os.path.isfile(go_mod):
        raise RuntimeError(f"go.mod not found at {go_mod}")
    with open(go_mod, encoding="utf-8") as file:
        match = re.search(rf"{re.escape(module)}\s+v([^\s]+)", file.read())
    if match is None:
        raise RuntimeError(f"{module} version not found in {go_mod}")
    return match.group(1)


def deepdoc_ort_version(repo_root: str) -> str:
    """Read the ONNX Runtime version the in-process (Go) DeepDoc backend links
    from internal/common/model_assets.go's DeepDocORTVersion const.

    ORT is the one native lib whose version is owned by Go source (not go.mod),
    so both build.sh and this script parse the SAME const — no second hardcoded
    copy to drift."""
    path = os.path.join(repo_root, "internal", "common", "model_assets.go")
    if not os.path.isfile(path):
        raise RuntimeError(f"model_assets.go not found at {path}")
    with open(path, encoding="utf-8") as file:
        match = re.search(r'DeepDocORTVersion\s*=\s*"([^"]+)"', file.read())
    if match is None:
        raise RuntimeError(f"DeepDocORTVersion const not found in {path}")
    return match.group(1)


def pdfium_static_version(repo_root: str) -> str:
    """Return the pinned pdfium build number from the single shared bash source
    of truth tools/scripts/native_lib_version.sh.

    pdfium (kognitos/pdfium-static) is not a Go module, so unlike
    office_oxide / pdf_oxide it cannot be derived from go.mod; its bare numeric
    build number is the one constant exported by pdfium_static_version() and
    sourced by both this script and build.sh."""
    return _native_lib_version(repo_root, "pdfium_static_version")


def _native_lib_version(repo_root: str, function: str) -> str:
    script = os.path.join(repo_root, "tools", "scripts", "native_lib_version.sh")
    if not os.path.isfile(script):
        raise RuntimeError(f"native_lib_version.sh not found at {script}")
    result = subprocess.run(
        ["bash", "-c", 'source "$1" >/dev/null 2>&1 && "$2"', "bash", script, function],
        capture_output=True,
        text=True,
        check=False,
    )
    if result.returncode != 0:
        raise RuntimeError(f"{function} failed: {result.stderr.strip()}")
    version = result.stdout.strip()
    if not version:
        raise RuntimeError(f"{function} produced no output")
    return version


# ── URL builders ──────────────────────────────────────────────────────────
# Every download URL is assembled from the constants above via one of these
# helpers, so a version bump touches exactly one constant. Each takes the target
# (goos, goarch) and resolves the release asset filename from the per-platform
# maps above.


def pdf_oxide_url(repo_root: str, goos: str, goarch: str) -> str:
    """pdf_oxide go-ffi tarball for the target platform. The version is derived
    from go.mod so it always matches what the Go build actually links (no second
    hardcoded copy to drift -- mirrors office_oxide_url)."""
    version = go_module_version("github.com/yfedoseev/pdf_oxide/go", repo_root)
    return f"{gh_proxy()}https://github.com/yfedoseev/pdf_oxide/releases/download/v{version}/{PDF_OXIDE_ASSETS[(goos, goarch)]}"


def pdfium_url(goos: str, goarch: str) -> str:
    """pdfium static library tarball for the target platform."""
    return f"{gh_proxy()}https://github.com/kognitos/pdfium-static/releases/download/chromium%2F{PDFIUM_VERSION}/{PDFIUM_STATIC_ASSETS[(goos, goarch)]}"


def pdfium_required_files(goos: str) -> list[str]:
    """Required files inside the pdfium-static archive for `goos`.

    kognitos/pdfium-static bundles lib/libc++.a and lib/libc++abi.a only in the
    Linux tarballs (which build.sh links with -fuse-ld=lld on Linux); the macOS
    tarballs ship lib/libpdfium.a and include/fpdfview.h and rely on the system
    libc++ from the macOS SDK.
    """
    if goos == "linux":
        return ["lib/libpdfium.a", "lib/libc++.a", "lib/libc++abi.a", "include/fpdfview.h"]
    return ["lib/libpdfium.a", "include/fpdfview.h"]


def pdfium_local_asset_name(goos: str, goarch: str) -> str:
    """Local deps/ filename for the pdfium tarball, suffixed with the resolved
    chromium build number so two pdfium versions never share a path.

    Unlike office_oxide / pdf_oxide (whose release asset sits under a v{version}
    tag) and onnxruntime (whose asset name embeds the version), pdfium's upstream
    asset name is version-agnostic (pdfium-linux-x64-static.tgz) and its .a
    carries no version stamp. The ONLY way to stop a stale same-named tarball
    from being silently reused is to make the on-disk name encode the version.
    The download URL is unchanged (still points at the upstream version-agnostic
    asset); only the local name is versioned."""
    base = PDFIUM_STATIC_ASSETS[(goos, goarch)]
    root, ext = os.path.splitext(base)
    return f"{root}-{PDFIUM_VERSION}{ext}"


def office_oxide_url(repo_root: str, goos: str, goarch: str) -> str:
    """office_oxide native tarball for the target platform. The version is
    derived from go.mod so it always matches what the Go build actually links
    (no second hardcoded copy to drift)."""
    version = go_module_version("github.com/yfedoseev/office_oxide/go", repo_root)
    return f"{gh_proxy()}https://github.com/yfedoseev/office_oxide/releases/download/v{version}/{OFFICE_OXIDE_ASSETS[(goos, goarch)]}"


# ── ONNX Runtime release asset helpers ─────────────────────────────────────


def ort_target(goos: str, goarch: str) -> str:
    """infiniflow/ragflow-build release target for (goos, goarch).

    The release publishes one zip per target: linux-x86_64, linux-aarch64,
    osx-arm64 and osx-universal. There is no osx-x86_64 — Intel Macs use the
    universal archive (x86_64 + arm64 in one .a).
    """
    if goos == "linux":
        return "linux-x86_64" if goarch == "amd64" else "linux-aarch64"
    return "osx-universal" if goarch == "amd64" else "osx-arm64"


def ort_asset_name(version: str, target: str) -> str:
    """Release asset filename under infiniflow/ragflow-build tag onnxruntime-v{version}."""
    return f"onnxruntime-v{version}-{target}.zip"


def ort_url(version: str, target: str) -> str:
    return f"{gh_proxy()}https://github.com/infiniflow/ragflow-build/releases/download/{ORT_RELEASE_TAG}/{ort_asset_name(version, target)}"


def ort_extracted_dir(version: str, target: str) -> str:
    """Top-level directory name INSIDE the release zip (what extractall creates)."""
    return f"onnxruntime-v{version}-{target}"


ORT_VARIANT_SUFFIXES = ("-glibc2_28", "-full")


def requested_ort_variant() -> str:
    """Read and validate DEEPDOC_ORT_VARIANT, mirroring tools/scripts/ort_variant.sh.

    Unset means the legacy default (cpu). An explicitly empty or unknown value
    must fail loudly instead of silently falling back to the minimal archive,
    which would reintroduce the minimal/full selection ambiguity build.sh guards
    against.
    """
    raw = os.environ.get("DEEPDOC_ORT_VARIANT")
    if raw is None:
        return "cpu"
    if raw in ("cpu", "gpu", "full"):
        return raw
    raise ValueError(f"unknown DEEPDOC_ORT_VARIANT={raw!r} (expected cpu, gpu or full)")


def ort_dir_variant_base(name: str) -> str | None:
    """Strip a known ORT variant suffix from a normalized dir name.

    Returns the shared version+platform base, or None when the name carries no
    recognized suffix (e.g. the macOS minimal dir).
    """
    for suffix in ORT_VARIANT_SUFFIXES:
        if name.endswith(suffix):
            return name[: -len(suffix)]
    return None


def ort_normalized_dir(version: str, goos: str, goarch: str, variant: str | None = None) -> str:
    """Directory name build.sh's `find ... -name '*.a'` glob expects under static_lib.

    Not the zip's own top-level dir: build.sh matches the onnxruntime release
    layout (onnxruntime-<os>-<arch>-static_lib-<version>[-glibc2_28]), so
    extract_onnxruntime() renames the extracted dir to this. The glibc suffix
    exists on Linux only.

    `variant` (cpu/gpu/full) selects the archive-dir suffix; None keeps the
    legacy minimal name so existing 3-argument callers are unchanged. The zip
    itself always holds the minimal archive, so extraction still targets the
    minimal dir -- a requested full variant only changes which dir is expected
    to be present (and therefore protected from pruning).
    """
    if variant is None:
        variant = "cpu"
    if variant not in ("cpu", "gpu", "full"):
        raise ValueError(f"unknown DEEPDOC_ORT_VARIANT={variant!r} (expected cpu, gpu or full)")
    full_variant = variant in ("gpu", "full")
    if goos == "linux":
        arch_token = "x64" if goarch == "amd64" else "aarch64"
        suffix = "-full" if full_variant else "-glibc2_28"
        return f"onnxruntime-linux-{arch_token}-static_lib-{version}{suffix}"
    arch_token = "universal" if goarch == "amd64" else "arm64"
    suffix = "-full" if full_variant else ""
    return f"onnxruntime-osx-{arch_token}-static_lib-{version}{suffix}"


def _repo_root() -> str:
    """Walk up from this file to the repo root (the directory holding go.mod).

    The script lives at tools/scripts/, two levels below the repo root, so a
    fixed parent-count would break if it is ever moved again; searching for
    go.mod keeps REPO_ROOT correct regardless of nesting."""
    d = os.path.dirname(os.path.abspath(__file__))
    while d and d != os.path.dirname(d):
        if os.path.isfile(os.path.join(d, "go.mod")):
            return d
        d = os.path.dirname(d)
    raise RuntimeError("go.mod not found: cannot locate repo root")


REPO_ROOT = _repo_root()

# Bind the native-library versions to their single source of truth (see the
# version block above). Keeping these as module-level constants means every
# downstream URL/dir builder still references ORT_VERSION / PDFIUM_VERSION, but
# the bare values now live in exactly one place upstream (model_assets.go and
# native_lib_version.sh) — bumping a version needs no edit here.
ORT_VERSION = deepdoc_ort_version(REPO_ROOT)
PDFIUM_VERSION = pdfium_static_version(REPO_ROOT)

# Downloaded archives are anchored under deps/ (ignored by .gitignore
# via *.tgz / deps/*.zip) regardless of the caller's working directory,
# so a move of this script does not scatter large files into tools/scripts/.
RAGFLOW_DEPS_DIR = os.path.join(REPO_ROOT, "deps")
NATIVE_LIBS_DIR = os.path.expanduser("~/ragflow-native-libs")


def native_libs_dir():
    """Resolve where native static libraries are written/read.

    Honours RAGFLOW_NATIVE_LIBS_DIR so a CI builder can mount a pre-populated
    user cache (e.g. ~/ragflow-native-libs) at a configurable path and the
    downloader agrees with build.sh on that location. Falls back to the
    in-home default when the variable is unset or empty.
    """
    return os.environ.get("RAGFLOW_NATIVE_LIBS_DIR") or NATIVE_LIBS_DIR


def ensure_deps_dir():
    """Make sure RAGFLOW_DEPS_DIR exists before any chdir into it.

    In a product image build the go-builder stage does not carry a deps/
    checkout, so a bare os.chdir(RAGFLOW_DEPS_DIR) would raise
    FileNotFoundError before the auto-download fallback could run. Creating it
    here lets the downloader proceed and fetch archives on demand.
    """
    os.makedirs(RAGFLOW_DEPS_DIR, exist_ok=True)


def _sha256_of(path):
    """sha256 of a file, streamed in chunks so large archives don't blow memory."""
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def infinity_package_formats(goos):
    if goos == "linux":
        try:
            release = platform.freedesktop_os_release()
        except OSError:
            release = {}
        distro = {release.get("ID", ""), *release.get("ID_LIKE", "").split()}
        if distro & {"debian", "ubuntu"} and shutil.which("dpkg-deb"):
            return ("deb", "tar.gz", "tgz")
        rpm_distros = {"fedora", "rhel", "centos", "rocky", "almalinux", "suse", "opensuse", "opensuse-tumbleweed"}
        if distro & rpm_distros and shutil.which("rpm2archive"):
            return ("rpm", "tar.gz", "tgz")
    return ("tar.gz", "tgz")


INFINITY_PACKAGE_ARCHES = {("linux", "amd64"): "x86_64-v3", ("linux", "arm64"): "arm64", ("darwin", "arm64"): "arm64"}


def infinity_package_arch(goos, goarch):
    arch = INFINITY_PACKAGE_ARCHES.get((goos, goarch))
    if arch is None:
        raise RuntimeError(f"Unsupported Infinity development package target {goos}/{goarch}; expected Linux x86-64-v3, Linux ARM64, or Apple Silicon")
    return arch


def infinity_package_asset(tag, goos, goarch, checksums, formats):
    version, _, suffix = tag[1:].partition("-")
    suffix = suffix.replace("-", ".")
    filename_version = version + (f"-{suffix}" if suffix else "")
    legacy_version = version + (f".{suffix}" if suffix else "")
    arch = infinity_package_arch(goos, goarch)
    legacy_arch = "aarch64" if (goos, goarch) == ("linux", "arm64") else arch
    asset_os = "macos" if goos == "darwin" else goos
    for extension in formats:
        for name in (
            f"infinity-dev-{asset_os}-{arch}-{filename_version}.{extension}",
            f"infinity-dev-{legacy_arch}-{legacy_version}.{extension}",
        ):
            if name in checksums:
                return name, extension
    raise RuntimeError(f"Infinity {tag} has no checksummed development package for {goos}/{goarch}")


INFINITY_REQUIRED_FILES = (
    "usr/lib/libinfinity_embedded.a",
    "usr/lib/librag_analyzer.a",
    "usr/include/infinity/infinity_embedded.h",
    "usr/include/infinity/rag_analyzer_c_api.h",
    "usr/share/infinity-dev/resource/rag/huqie.trie",
    "usr/share/infinity-dev/resource/opencc/zht2zhs.ini",
    "usr/share/infinity-dev/resource/wordnet/index.noun",
)


@contextlib.contextmanager
def _cache_lock(lock_path):
    """Serialize mutations to a shared native-lib cache path on POSIX hosts."""
    import fcntl  # Linux and macOS downloader path.

    os.makedirs(os.path.dirname(lock_path), exist_ok=True)
    with open(lock_path, "a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        yield


def _swap_dir_into_place(extracted, target, work):
    """Replace `target` with `extracted`, restoring the previous tree if rename fails."""
    previous = None
    if os.path.lexists(target):
        previous = os.path.join(work, "previous")
        os.rename(target, previous)
    try:
        os.rename(extracted, target)
    except BaseException:
        if previous is not None and os.path.lexists(previous) and not os.path.lexists(target):
            try:
                os.rename(previous, target)
            except OSError as exc:
                print(f"  WARNING: failed to restore {target} from {previous}: {exc}", file=sys.stderr)
        raise


def download_infinity_dev(tag, goos, goarch):
    infinity_package_arch(goos, goarch)
    if not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9]+(?:[.-][A-Za-z0-9]+)*)?", tag):
        raise RuntimeError(f"Invalid Infinity release tag {tag!r}; expected a version such as v0.7.6-dev2")
    target = os.path.join(native_libs_dir(), "infinity-embedded", tag, f"{goos}-{goarch}")
    if native_lib_provisioned(target, INFINITY_REQUIRED_FILES):
        return target

    # Serialize cache misses for this release and platform to avoid duplicate downloads.
    with _cache_lock(f"{target}.lock"):
        if native_lib_provisioned(target, INFINITY_REQUIRED_FILES):
            return target

        url = f"{gh_proxy()}https://github.com/infiniflow/infinity/releases/download/{tag}"
        with requests.get(f"{url}/SHA256SUMS", timeout=(15, 60)) as response:
            response.raise_for_status()
            checksums = {}
            for line in response.text.splitlines():
                fields = line.split()
                if len(fields) == 2 and re.fullmatch(r"[0-9a-f]{64}", fields[0]):
                    # GitHub used dots for tildes in the older download filenames.
                    name = fields[1].lstrip("*").removeprefix("./").replace("~", ".")
                    checksums[name] = fields[0]
        name, extension = infinity_package_asset(tag, goos, goarch, checksums, infinity_package_formats(goos))
        print(f"Downloading Infinity {tag}: {name}", flush=True)
        with tempfile.TemporaryDirectory(dir=os.path.dirname(target)) as work:
            package = os.path.join(work, name)
            download_with_progress(f"{url}/{name}", package)
            if _sha256_of(package) != checksums[name]:
                raise RuntimeError(f"SHA-256 mismatch for {name}")

            payload = package
            if extension in {"deb", "rpm"}:
                command = ["dpkg-deb", "--fsys-tarfile", package] if extension == "deb" else ["rpm2archive", "--nocompression", "-"]
                payload = os.path.join(work, "payload.tar")
                with open(package, "rb") as source, open(payload, "wb") as output:
                    subprocess.run(command, stdin=source, stdout=output, check=True)

            extracted = os.path.join(work, "extracted")
            extract_safe_native_tar(payload, extracted)
            if extension in {"tar.gz", "tgz"}:
                (top_dir,) = os.listdir(extracted)
                extracted = os.path.join(extracted, top_dir)
            if not native_lib_provisioned(extracted, INFINITY_REQUIRED_FILES):
                raise RuntimeError(f"{name} is missing an Infinity library, header, or dictionaries")
            _swap_dir_into_place(extracted, target, work)
    return target


def download_with_progress(url, filename):
    """Download URL to FILENAME atomically (temp file, then move on success).

    A failed or empty download leaves any previous valid file untouched, so an
    interrupted run never destroys a working dependency tree."""
    filename = os.fspath(filename)
    temporary = None
    try:
        with requests.get(url, stream=True, timeout=(15, 60)) as response:
            response.raise_for_status()
            total_size = int(response.headers.get("content-length", 0))
            with tempfile.NamedTemporaryFile(dir=os.path.dirname(os.path.abspath(filename)), delete=False) as file:
                temporary = file.name
                downloaded = 0
                for data in response.iter_content(1 << 20):
                    file.write(data)
                    downloaded += len(data)
                    if total_size > 0:
                        progress = (downloaded / total_size) * 100
                        sys.stdout.write(f"\rProgress: {progress:.1f}% ({downloaded}/{total_size} bytes)")
                        sys.stdout.flush()
            if downloaded == 0:
                raise requests.RequestException(f"Empty dependency download: {url}")
            os.replace(temporary, filename)
    finally:
        if temporary is not None and os.path.exists(temporary):
            os.unlink(temporary)
    print()


def _valid_download(filename):
    """True when FILENAME is a non-empty, structurally valid archive of its kind."""
    if not os.path.isfile(filename) or os.path.getsize(filename) == 0:
        return False
    if filename.endswith((".tar.gz", ".tgz")):
        if not tarfile.is_tarfile(filename):
            return False
        if os.path.basename(filename) in OFFICE_OXIDE_ASSETS.values():
            version = go_module_version("github.com/yfedoseev/office_oxide/go", REPO_ROOT)
            with tarfile.open(filename) as archive:
                try:
                    member = next((m for m in archive.getmembers() if os.path.normpath(m.name) == "lib/liboffice_oxide.a"), None)
                    if member is None:
                        return False
                    library = archive.extractfile(member)
                    if library is None:
                        return False
                    with library:
                        return b"\x00" + version.encode() + b"\x00" in library.read()
                except (KeyError, tarfile.TarError, EOFError):
                    return False
        if os.path.basename(filename) in PDF_OXIDE_ASSETS.values():
            # Mirror office_oxide: reject a tarball whose embedded .a does NOT
            # carry the version go.mod pins. A stale same-named archive (e.g.
            # left over from a prior pdf_oxide bump) is otherwise reused here and
            # only fails later at extraction ("missing required native files or
            # version <current>"), far from the cause. The .a lives under
            # lib/<goos>_<goarch>/ (per PDF_OXIDE_ASSETS) and is stamped with a
            # plain-text `pdf_oxide <version>` token (stamp_format="text").
            version = go_module_version("github.com/yfedoseev/pdf_oxide/go", REPO_ROOT)
            goos, goarch = next(k for k, v in PDF_OXIDE_ASSETS.items() if v == os.path.basename(filename))
            member_name = f"lib/{goos}_{goarch}/libpdf_oxide.a"
            with tarfile.open(filename) as archive:
                try:
                    member = next((m for m in archive.getmembers() if os.path.normpath(m.name) == member_name), None)
                    if member is None:
                        return False
                    library = archive.extractfile(member)
                    if library is None:
                        return False
                    with library:
                        return _stamp_present(library.read(), version, "text")
                except (KeyError, tarfile.TarError, EOFError):
                    return False
        return True
    if filename.endswith(".zip"):
        return zipfile.is_zipfile(filename)
    return True


def _stamp_present(data, version, stamp_format):
    """True when the .a archive DATA carries VERSION as a known stamp form.

    Different native libs embed their version stamp differently:
      - office_oxide embeds a null-delimited token (b"\\x00"+version+b"\\x00");
      - pdf_oxide embeds a plain-text token (b"pdf_oxide "+version).
    Accepting both keeps the extractor library-agnostic while still rejecting a
    .a that does not actually contain the expected version."""
    needle = version.encode()
    if stamp_format == "null":
        return b"\x00" + needle + b"\x00" in data
    if stamp_format == "text":
        return (b"pdf_oxide " + needle in data) or (b"\x00" + needle + b"\x00" in data)
    return needle in data


def native_lib_provisioned(directory, required_files, version=None, stamp_format="null", *, platform=None, archive_hash=None):
    """Check required files and version stamps in a provisioned native library.

    PDFium callers also supply the target platform and, when available, the
    archive hash so download and extraction use the same cache validation.
    """
    if platform is not None or archive_hash is not None:
        stamp_path = os.path.join(directory, ".ragflow_platform")
        try:
            with open(stamp_path, encoding="utf-8") as stamp_file:
                lines = stamp_file.read().splitlines()
        except OSError:
            return False
        stamp_platform = lines[0].strip() if lines else ""
        stamp_hash = lines[1].strip() if len(lines) > 1 else ""
        if platform is not None:
            platform_token = f"{platform[0]}/{platform[1]}" if isinstance(platform, tuple) else str(platform)
            if stamp_platform != platform_token:
                return False
        if archive_hash is not None and stamp_hash != archive_hash:
            return False
    for name in required_files:
        path = os.path.join(directory, name)
        if not os.path.isfile(path) or os.path.getsize(path) == 0:
            return False
        if version is not None and name.endswith(".a"):
            with open(path, "rb") as file:
                if not _stamp_present(file.read(), version, stamp_format):
                    return False
    return True


def extract_safe_native_tar(archive_path, target):
    with tarfile.open(archive_path) as archive:
        members = archive.getmembers()
        for member in members:
            if os.path.isabs(member.name) or ".." in member.name.split("/") or not (member.isfile() or member.isdir()):
                raise tarfile.TarError(f"Unsafe native archive member: {member.name}")
        archive.extractall(target, members=members)


def _extract_native_archive(archive_path, target, required_files, version=None, stamp_format="null", *, platform=None, archive_hash=None):
    """Extract ARCHIVE_PATH into TARGET, verifying REQUIRED_FILES (and, for .a
    files, an optional VERSION stamp) before promoting the staged tree.

    STAMP_FORMAT selects how the version is embedded in the .a:
      - "null": office_oxide's b"\\x00"+version+b"\\x00" token;
      - "text": pdf_oxide's plain b"pdf_oxide "+version token (also accepts a
        null-delimited token, so a format switch does not silently break).

    Path-traversal / absolute / non-regular members are rejected before
    extraction, and an incomplete archive raises instead of replacing a
    previously good directory."""
    platform_token = None
    if platform is not None:
        platform_token = f"{platform[0]}/{platform[1]}" if isinstance(platform, tuple) else str(platform)

    if native_lib_provisioned(target, required_files, version, stamp_format, platform=platform, archive_hash=archive_hash):
        print(f"  ✓ {os.path.basename(target)} already extracted to {target}")
        return
    with _cache_lock(f"{target}.lock"):
        if native_lib_provisioned(target, required_files, version, stamp_format, platform=platform, archive_hash=archive_hash):
            print(f"  ✓ {os.path.basename(target)} already extracted to {target}")
            return
        with tempfile.TemporaryDirectory(dir=os.path.dirname(target)) as work:
            staging = os.path.join(work, "extracted")
            os.makedirs(staging)
            extract_safe_native_tar(archive_path, staging)
            if not native_lib_provisioned(staging, required_files, version, stamp_format):
                raise RuntimeError(f"{archive_path} is missing required native files or version {version}")
            if platform_token is not None or archive_hash is not None:
                with open(os.path.join(staging, ".ragflow_platform"), "w", encoding="utf-8") as stamp_file:
                    if platform_token is not None:
                        stamp_file.write(f"{platform_token}\n")
                    else:
                        stamp_file.write("\n")
                    if archive_hash is not None:
                        stamp_file.write(f"{archive_hash}\n")
            _swap_dir_into_place(staging, target, work)
    print(f"  ✓ extracted {os.path.basename(archive_path)} to {target}")


def extract_native_lib(archive_path, subdir, dir_version, required_files, stamp_version=None, stamp_format="null", *, platform=None):
    """Extract a native static archive into the version-keyed cache dir
    ~/ragflow-native-libs/<subdir>/<dir_version>/.

    The version-keyed dir (e.g. v7809) — NOT a flat layout — is what lets a
    single mounted user cache hold several native-lib versions at once, so PRs
    pinned to different go.mod versions all build offline. Idempotent: when the
    target dir already holds the required files (matching stamp_version for
    office_oxide) the extraction is skipped, so re-running the downloader is a
    no-op for an already-provisioned cache.

    STAMP_FORMAT is forwarded to _extract_native_archive (see its docstring):
    "null" for office_oxide, "text" for pdf_oxide. PDFium has no embedded version
    stamp. It passes PLATFORM to key cache reuse on the target and archive hash.

    Returns True when extraction ran or was skipped-successfully (the dir is in
    place afterwards), False when the archive is absent (caller must then
    download it). Re-raises the underlying tar/validation error after purging a
    corrupt archive."""
    if not os.path.isfile(archive_path):
        print(f"  Skipping extraction: {os.path.basename(archive_path)} not found")
        return False
    target = os.path.join(native_libs_dir(), subdir, dir_version)
    archive_hash = _sha256_of(archive_path) if platform is not None else None
    try:
        _extract_native_archive(archive_path, target, required_files, stamp_version, stamp_format, platform=platform, archive_hash=archive_hash)
    except (tarfile.TarError, EOFError, RuntimeError):
        os.unlink(archive_path)
        raise
    return True


def _stale_onnxruntime_dirs(static_lib_dir, expected_dir):
    if not os.path.isdir(static_lib_dir):
        return []
    keep_base = ort_dir_variant_base(expected_dir) or expected_dir
    requested_variant = requested_ort_variant()
    keep = {expected_dir}
    if requested_variant in ("gpu", "full"):
        keep.add(f"{keep_base}-full")
    stale_dirs = []
    for name in os.listdir(static_lib_dir):
        if not name.startswith("onnxruntime-"):
            continue
        if name in keep:
            continue
        name_base = ort_dir_variant_base(name)
        if name_base is not None and name_base == keep_base:
            # Another supported variant of the same pinned version/platform.
            # A suffix-less stray dir is NOT a supported variant and must be
            # pruned: the default wildcard link glob would otherwise link it.
            continue
        stale_dirs.append(os.path.join(static_lib_dir, name))
    return stale_dirs


def prune_stale_onnxruntime(static_lib_dir, expected_dir):
    """Remove genuinely stale ONNX Runtime dirs under static_lib, but keep the
    supported variants of the pinned version+platform.

    A version bump or a foreign-arch run on a shared cache must not leave two
    different ORT builds for build.sh's `find ... -name '*.a'` to link (duplicate
    symbols / wrong version). However, the -glibc2_28 (minimal) and -full dirs
    of the SAME pinned version are now both supported variants: the minimal one
    is what the bundled zip produces, while the full one is pre-staged manually
    for accelerated builds. Deleting the sibling variant would destroy that
    manual, non-downloadable input on every downloader run.

    The `DEEPDOC_ORT_VARIANT` the build requested is derived here so the variant
    dir it depends on is explicitly in the keep set, independent of which dir
    the zip extraction populates."""
    for stale in _stale_onnxruntime_dirs(static_lib_dir, expected_dir):
        print(f"  Removing stale ONNX Runtime dir: {stale}")
        shutil.rmtree(stale)


def has_static_archives(directory):
    """True when `directory` holds at least one static archive (.a)."""
    return any(f.endswith(".a") for _, _, files in os.walk(directory) for f in files)


ORT_ARCHIVE_SHA_FILE = ".ragflow_archive_sha"


def _ort_archive_sha_matches(version_dir, expected_sha):
    """True when `version_dir` holds `.a` archives stamped with `expected_sha`."""
    if not expected_sha or not os.path.isdir(version_dir) or not has_static_archives(version_dir):
        return False
    sha_path = os.path.join(version_dir, ORT_ARCHIVE_SHA_FILE)
    if not os.path.isfile(sha_path):
        return False
    try:
        with open(sha_path, encoding="utf-8") as sha_file:
            return sha_file.read().strip() == expected_sha
    except OSError:
        return False


def _ort_extracted_current(expected_path, archive_sha):
    if not (os.path.isdir(expected_path) and has_static_archives(expected_path)):
        return False
    if archive_sha is None:
        return True
    return _ort_archive_sha_matches(expected_path, archive_sha)


def extract_onnxruntime(static_lib_dir, archive_path, expected_dir, *, archive_sha=None):
    """Ensure the ONNX Runtime static archives for `expected_dir` sit under
    `static_lib_dir`. Returns True when that dir is available afterwards
    (extracted now or already present), False when the archive is missing.

    The zip wraps everything in a version-stamped top-level dir
    (onnxruntime-v{version}-<target>/, see ort_extracted_dir), so a present
    `static_lib_dir` is NOT evidence that THIS version is extracted: after a
    version bump the stale dir is pruned and the new one must be extracted.
    When `archive_sha` is supplied, an existing dir must also carry a matching
    `.ragflow_archive_sha` stamp so a re-issued archive refreshes it atomically
    under the cache lock instead of being deleted in advance.
    """
    normalized = os.path.join(static_lib_dir, expected_dir)
    # Lock-free fast path keeps read-only mounted caches working when the
    # expected dir is already current and there are no stale dirs to prune.
    if _ort_extracted_current(normalized, archive_sha) and not _stale_onnxruntime_dirs(static_lib_dir, expected_dir):
        print(f"  ✓ onnxruntime/static_lib ({expected_dir}) already extracted to {normalized}")
        stamp_onnxruntime_version(static_lib_dir, expected_dir, ORT_VERSION)
        return True
    if not _ort_extracted_current(normalized, archive_sha) and not os.path.isfile(archive_path):
        print(f"  Skipping extraction: {os.path.basename(archive_path)} not found")
        return False
    with _cache_lock(f"{static_lib_dir}.lock"):
        prune_stale_onnxruntime(static_lib_dir, expected_dir)
        if _ort_extracted_current(normalized, archive_sha):
            print(f"  ✓ onnxruntime/static_lib ({expected_dir}) already extracted to {normalized}")
            stamp_onnxruntime_version(static_lib_dir, expected_dir, ORT_VERSION)
            return True
        if not os.path.isfile(archive_path):
            print(f"  Skipping extraction: {os.path.basename(archive_path)} not found")
            return False
        os.makedirs(static_lib_dir, exist_ok=True)
        print(f"  Extracting {os.path.basename(archive_path)} → {static_lib_dir}")
        with tempfile.TemporaryDirectory(dir=static_lib_dir) as work:
            staging = os.path.join(work, "extracted")
            os.makedirs(staging)
            with zipfile.ZipFile(archive_path) as zf:
                zf.extractall(staging)
                top_level = {name.split("/", 1)[0] for name in zf.namelist() if name.strip("/")}
            # The zip's top-level dir (onnxruntime-v{version}-<target>) is not the
            # name build.sh's glob and the stale-dir check above expect, so rename
            # it to `expected_dir` — every consumer then shares one name convention.
            extracted = staging
            if len(top_level) == 1:
                candidate = os.path.join(staging, top_level.pop())
                if os.path.isdir(candidate):
                    extracted = candidate
            primary = os.path.join(extracted, "lib", "libonnxruntime.a")
            if not os.path.isfile(primary) or os.path.getsize(primary) == 0:
                raise RuntimeError(f"{archive_path} is missing required nonempty lib/libonnxruntime.a")
            if archive_sha is not None:
                with open(os.path.join(extracted, ORT_ARCHIVE_SHA_FILE), "w", encoding="utf-8") as sha_file:
                    sha_file.write(f"{archive_sha}\n")
            _swap_dir_into_place(extracted, normalized, work)
        # Pre-create the version-stamp symlink (Fix #2) while the cache is still
        # writable, so a read-only CI mount already has it and build.sh's stamp step
        # is a no-op there.
        stamp_onnxruntime_version(static_lib_dir, expected_dir, ORT_VERSION)
    return True


def stamp_onnxruntime_version(static_lib_dir, normalized_dir, version):
    """Pre-create the version-stamp ORT symlink inside the native cache.

    build.sh keys its ORT link flag on onnxruntime/static_lib/v<version>-<sha16>/
    (the sha16 disambiguates a re-issued archive of the same version). That dir
    is created HERE, at population time when the cache is still writable, with a
    RELATIVE symlink to the real libonnxruntime.a so it resolves under any mount
    point. Idempotent: an existing correct symlink is left untouched, which keeps
    a read-only CI mount a no-op (build.sh's stamp step then skips the write)."""
    primary = os.path.join(static_lib_dir, normalized_dir, "lib", "libonnxruntime.a")
    if not os.path.isfile(primary):
        return
    sha16 = _sha256_of(primary)[:16]
    stamp_dir = os.path.join(static_lib_dir, f"v{version}-{sha16}")
    stamp_link = os.path.join(stamp_dir, "libonnxruntime.a")
    rel = os.path.relpath(primary, stamp_dir)
    if os.path.islink(stamp_link) and os.path.realpath(stamp_link) == os.path.realpath(primary):
        return
    os.makedirs(stamp_dir, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=stamp_dir) as work:
        tmp_link = os.path.join(work, os.path.basename(stamp_link))
        os.symlink(rel, tmp_link)
        os.replace(tmp_link, stamp_link)


def _fetch_ort_sidecar_sha(url):
    """Fetch the published `<asset>.sha256` sidecar for the ORT archive.

    The infiniflow/ragflow-build zip is occasionally re-issued under the SAME
    tag/asset name with patched content, so a stale local copy would link the
    wrong build. Returns the expected digest, or None when the sidecar cannot
    be fetched (best-effort; the downloader then falls back to the legacy
    existence check)."""
    try:
        resp = requests.get(url, timeout=30)
        resp.raise_for_status()
        return resp.text.split()[0]
    except Exception as exc:  # noqa: BLE001 - best-effort; fall back to legacy
        print(f"  WARNING: could not fetch {url} ({exc}); skipping checksum")
        return None


def _download_ort_archive(archive_path, goos, goarch):
    """Download the ORT release zip, verifying it against the published
    .sha256 sidecar so a re-issued archive is always refreshed.

    Returns the verified archive sha256 (or local sha256 for a newly downloaded
    zip when no sidecar was fetched; None when reusing a local zip without a
    sidecar) so extract_onnxruntime can atomically replace an outdated extracted
    dir under the shared cache lock instead of deleting it in advance.

    Skips downloading when the extracted shared cache dir already holds `.a`
    archives stamped with the published sha256, avoiding redundant downloads
    on ephemeral CI workspaces."""
    target = ort_target(goos, goarch)
    url = ort_url(ORT_VERSION, target)
    expected_sha = _fetch_ort_sidecar_sha(url + ".sha256")
    version_dir = os.path.join(native_libs_dir(), "onnxruntime", "static_lib", ort_normalized_dir(ORT_VERSION, goos, goarch))
    if expected_sha is not None and _ort_archive_sha_matches(version_dir, expected_sha):
        print(f"  ✓ onnxruntime {ORT_VERSION} already provisioned at {version_dir} (sha256 {expected_sha}); skipping download")
        return expected_sha
    if os.path.isfile(archive_path) and os.path.getsize(archive_path) > 0:
        if expected_sha is not None:
            actual = _sha256_of(archive_path)
            if actual == expected_sha:
                print(f"  ✓ {os.path.basename(archive_path)} checksum matches released {expected_sha}; skipping download")
                return expected_sha
            print(f"  {os.path.basename(archive_path)} checksum mismatch (local {actual} != released {expected_sha}); re-downloading")
        elif _valid_download(archive_path):
            return None
    download_with_progress(url, archive_path)
    if expected_sha is not None:
        actual = _sha256_of(archive_path)
        if actual != expected_sha:
            os.unlink(archive_path)
            print(f"  ERROR: {os.path.basename(archive_path)} checksum mismatch after download (got {actual}, expected {expected_sha})", file=sys.stderr)
            sys.exit(1)
        print(f"  ✓ {os.path.basename(archive_path)} checksum verified ({actual})")
    if not _valid_download(archive_path):
        os.unlink(archive_path)
        raise RuntimeError(f"Invalid downloaded dependency: {os.path.basename(archive_path)}")
    return expected_sha if expected_sha is not None else _sha256_of(archive_path)


# ── Runtime resources the local Go dev server also needs ───────────────────
# The build-facing native `.a` libs above let the server LINK; these let it
# RUN, parse documents and count tokens. Fetched here too so a developer runs
# THIS script once and the environment is ready. Landing paths match
# deps/download_deps.py, so re-running that image script never
# re-downloads an already-present asset.


# cl100k BPE table. Hosted on Azure blob storage (NOT a GitHub release), so the
# GitHub mirror prefix does not apply and is deliberately omitted.
def cl100k_url() -> str:
    return "https://openaipublic.blob.core.windows.net/encodings/cl100k_base.tiktoken"


HF_DEEPDOC_REPO = "InfiniFlow/deepdoc"
HF_DEEPDOC_MODEL_FILES = ["det.ort", "layout.ort", "tsr.ort", "rec.ort", "ocr.res"]


# Embedding tokenizer assets the Go counters load. Inlined here (no separate
# manifest file) as the single source of truth this script reads directly; the
# image script deps/download_deps.py carries its own copy (no shared
# module, by design). One entry per tuple: (repo, file, kind).
#   runtime - the Go counters load it in production; the runtime images must ship
#             it and the loader must pin its SHA-1.
#   oracle  - only scripts/gen_tokenizer_oracle.py needs it to regenerate the
#             test fixtures, so it is deliberately NOT shipped to the image.
TOKENIZER_ASSETS = [
    ("BAAI/bge-m3", "sentencepiece.bpe.model", "runtime"),
    ("BAAI/bge-large-en-v1.5", "vocab.txt", "runtime"),
    ("Qwen/Qwen3-Embedding-0.6B", "tokenizer.json", "runtime"),
    ("intfloat/e5-mistral-7b-instruct", "tokenizer.json", "runtime"),
    ("BAAI/bge-m3", "tokenizer.json", "oracle"),
    ("BAAI/bge-large-en-v1.5", "tokenizer.json", "oracle"),
]


# Single huggingface_hub import seam, so the module stays importable (and its
# unit tests stay huggingface-free) without the dep installed.
def _hf_download(repo_id, filename, local_dir):
    """Lazy huggingface_hub import + download into LOCAL_DIR."""
    from huggingface_hub import hf_hub_download

    return hf_hub_download(repo_id=repo_id, filename=filename, local_dir=local_dir)


def download_cl100k():
    """Fetch the cl100k BPE table into deps/ (skip if already present)."""
    target = os.path.join(RAGFLOW_DEPS_DIR, "cl100k_base.tiktoken")
    if os.path.isfile(target) and os.path.getsize(target) > 0:
        print("  ✓ cl100k_base.tiktoken already present")
        return
    print(f"Downloading cl100k_base.tiktoken from {cl100k_url()}...")
    download_with_progress(cl100k_url(), target)


def load_tokenizer_assets(assets=None):
    """Validate and return the inlined tokenizer asset list as (repo, file, kind)
    tuples. When ASSETS is None, uses the module-level TOKENIZER_ASSETS.

    Fetched per file, not by snapshot: these repos also carry multi-GB weights
    we do not want. A malformed entry (bad kind, malformed repo, or an empty
    list) fails dependency preparation loudly instead of handing a broken tree
    to the image build."""
    items = TOKENIZER_ASSETS if assets is None else assets
    result = []
    for repo, filename, kind in items:
        if kind not in ("runtime", "oracle"):
            raise RuntimeError(f"unknown tokenizer asset kind {kind!r} for {repo}/{filename}")
        if "/" not in repo or not filename:
            raise RuntimeError(f"malformed tokenizer asset repo/file {repo}/{filename}")
        result.append((repo, filename, kind))
    if not result:
        raise RuntimeError("no tokenizer assets listed")
    return result


def download_go_models(use_china_mirrors=False):
    """Download the Go DeepDoc `.ort` weights so a Go dev can run the in-process
    backend with no further setup.

    Written into the repo's canonical model directory
    internal/rag/res/deepdoc/ (one level up from deps/). The Go server
    auto-discovers that directory, and build.sh --test-native defaults MODEL_DIR
    there too. A copy also lands under deps/huggingface.co/InfiniFlow/deepdoc/
    to keep the dependency image's existing build-context layout."""
    if use_china_mirrors:
        os.environ["HF_ENDPOINT"] = "https://hf-mirror.com"
    target_dir = os.path.join(REPO_ROOT, "internal", "rag", "res", "deepdoc")
    # CI bakes the exact DeepDoc weights into MODEL_DIR (the ragflow_deps
    # image's /opt/ragflow-deepdoc-models, also the runtime server's MODEL_DIR).
    # Reuse that tree instead of fetching ~100MB from Hugging Face every run —
    # the download pass already skips re-fetching the native .a libs for the same
    # reason, and these weights deserve the same treatment.
    model_dir = os.environ.get("MODEL_DIR")
    missing = []
    for fname in HF_DEEPDOC_MODEL_FILES:
        dest = os.path.join(target_dir, fname)
        if os.path.isfile(dest) and os.path.getsize(dest) > 0:
            print(f"  ✓ {fname} already present")
            continue
        if model_dir:
            src = os.path.join(model_dir, fname)
            if os.path.isfile(src) and os.path.getsize(src) > 0:
                os.makedirs(target_dir, exist_ok=True)
                shutil.copyfile(src, dest)
                print(f"  ✓ {fname} reused from MODEL_DIR ({model_dir})")
                continue
        print(f"Downloading deepdoc model {fname}...")
        try:
            _hf_download(repo_id=HF_DEEPDOC_REPO, filename=fname, local_dir=target_dir)
            if not os.path.isfile(dest) or os.path.getsize(dest) == 0:
                raise RuntimeError(f"Empty or missing model: {dest}")
        except Exception as e:  # noqa: BLE001 - collected and surfaced below
            missing.append((fname, e))
    if missing:
        for fname, e in missing:
            print(f"  ERROR: failed to download {fname}: {e}", file=sys.stderr)
        print(
            "\nThe Go in-process DeepDoc backend loads ONLY the .ort weights listed in\n"
            "HF_DEEPDOC_MODEL_FILES. They are fetched from "
            f"{HF_DEEPDOC_REPO} into:\n  {target_dir}\n"
            "Without them the backend cannot serve — the server exits with a fatal\n"
            '"no in-process DeepDoc backend serving". To recover:\n'
            "  - re-run this script (a transient HF/network error usually clears);\n"
            "  - behind the GFW, re-run with --china-mirrors (routes via hf-mirror.com);\n"
            "  - or copy the missing files into that directory by hand.",
            file=sys.stderr,
        )
        sys.exit(1)
    # Keep the dependency image's existing huggingface.co build-context layout.
    image_dir = os.path.join(RAGFLOW_DEPS_DIR, "huggingface.co", HF_DEEPDOC_REPO)
    os.makedirs(image_dir, exist_ok=True)
    for fname in HF_DEEPDOC_MODEL_FILES:
        shutil.copyfile(os.path.join(target_dir, fname), os.path.join(image_dir, fname))
    print(f"  ✓ Go DeepDoc models ready under {target_dir}")


def download_tokenizer_assets(use_china_mirrors=False):
    """Download the embedding tokenizer assets the Go counters load, into
    deps/huggingface.co/<repo>/<file> (the path internal/tokenizer
    searches and the one deps/Dockerfile builds its image from).

    A missing asset is fatal: models declaring its tokenizer refuse ingestion."""
    if use_china_mirrors:
        os.environ["HF_ENDPOINT"] = "https://hf-mirror.com"
    base = os.path.join(RAGFLOW_DEPS_DIR, "huggingface.co")
    missing = []
    try:
        entries = load_tokenizer_assets()
    except Exception as e:  # noqa: BLE001 - manifest missing/malformed is fatal
        missing.append(("<manifest>", "<manifest>", e))
    else:
        for repo_id, filename, _kind in entries:
            target_dir = os.path.join(base, repo_id)
            target_file = os.path.join(target_dir, filename)
            if os.path.isfile(target_file) and os.path.getsize(target_file) > 0:
                print(f"  ✓ {repo_id}/{filename} already present")
                continue
            os.makedirs(target_dir, exist_ok=True)
            print(f"Downloading tokenizer asset {repo_id}/{filename}...")
            try:
                _hf_download(repo_id=repo_id, filename=filename, local_dir=target_dir)
                if not os.path.isfile(target_file) or os.path.getsize(target_file) == 0:
                    raise RuntimeError(f"Empty or missing tokenizer asset: {target_file}")
            except Exception as e:  # noqa: BLE001 - collected and surfaced below
                missing.append((repo_id, filename, e))
    if missing:
        for repo_id, filename, e in missing:
            print(f"  ERROR: could not fetch {repo_id}/{filename}: {e}", file=sys.stderr)
        print(
            "\nThe embedding tokenizer counters in internal/tokenizer load these files from\n"
            f"  {base}\n"
            "Without one, models that declare its tokenizer cannot be ingested.\n"
            "The runtime images refuse to build on the same condition, so this script fails\n"
            "instead of handing a broken tree to the image build. To recover:\n"
            "  - re-run this script (a transient HF/network error usually clears);\n"
            "  - behind the GFW, re-run with --china-mirrors (routes via hf-mirror.com);\n"
            "  - or point MODEL_ASSETS_DIR at a directory holding the same layout.\n",
            file=sys.stderr,
        )
        sys.exit(1)
    print("  ✓ embedding tokenizer assets ready")


def native_lib_specs(goos, goarch):
    """Return (subdir, url, archive, dir_version, required_files, stamp_version,
    stamp_format) tuples for the three native static libs, shared by the download
    and extraction passes so both agree on the cache layout."""
    office_version = go_module_version("github.com/yfedoseev/office_oxide/go", REPO_ROOT)
    pdf_oxide_version = go_module_version("github.com/yfedoseev/pdf_oxide/go", REPO_ROOT)
    return [
        (
            "pdfium-static",
            pdfium_url(goos, goarch),
            pdfium_local_asset_name(goos, goarch),
            "v" + PDFIUM_VERSION,
            pdfium_required_files(goos),
            None,
            "null",
        ),
        (
            "pdf_oxide",
            pdf_oxide_url(REPO_ROOT, goos, goarch),
            PDF_OXIDE_ASSETS[(goos, goarch)],
            "v" + pdf_oxide_version,
            [f"lib/{goos}_{goarch}/libpdf_oxide.a", "include/pdf_oxide.h"],
            pdf_oxide_version,
            "text",
        ),
        (
            "office_oxide",
            office_oxide_url(REPO_ROOT, goos, goarch),
            OFFICE_OXIDE_ASSETS[(goos, goarch)],
            "v" + office_version,
            ["lib/liboffice_oxide.a", "include/office_oxide_c/office_oxide.h"],
            office_version,
            "null",
        ),
    ]


def download_native_archives(goos, goarch):
    """Download the pdfium/pdf_oxide/office_oxide tarballs, but skip a lib whose
    version-keyed cache dir (~/ragflow-native-libs/<lib>/v<ver>/) is already
    provisioned (e.g. a CI builder's mounted pre-baked native-libs cache) — the
    download pass consults that cache, not just the transient deps/ archive, so a
    valid pre-baked lib is not re-fetched. Falls back to the deps/ archive check,
    then network."""
    for subdir, url, archive, dir_version, required_files, stamp_version, stamp_format in native_lib_specs(goos, goarch):
        target = os.path.join(native_libs_dir(), subdir, dir_version)
        platform = (goos, goarch) if subdir == "pdfium-static" else None
        archive_hash = _sha256_of(archive) if platform is not None and os.path.isfile(archive) else None
        if native_lib_provisioned(target, required_files, stamp_version, stamp_format, platform=platform, archive_hash=archive_hash):
            print(f"  ✓ {subdir} {dir_version} already provisioned at {target}; skipping download")
            continue
        print(f"Downloading {archive} from {url}...")
        if _valid_download(archive):
            print(f"  ✓ {archive} already present")
            continue
        download_with_progress(url, archive)
        if not _valid_download(archive):
            os.unlink(archive)
            raise RuntimeError(f"Invalid downloaded dependency: {archive}")


def _run_ee_native_downloads(goos: str, goarch: str) -> None:
    """Invoke the optional native-library download extension hook when defined."""
    script_dir = os.path.dirname(os.path.abspath(__file__))
    if script_dir not in sys.path:
        sys.path.insert(0, script_dir)
    try:
        import download_dev_deps_ee  # type: ignore[import-not-found]
    except ImportError:
        return
    fn = getattr(download_dev_deps_ee, "download_ee_native_libs", None)
    if callable(fn):
        fn(goos, goarch)


def main():
    """Download the native static libraries the Go build links, then the runtime
    resources (cl100k BPE table, DeepDoc .ort weights, embedding tokenizer assets)
    the local Go dev server needs to run, parse and count tokens.

    This is the local-dev one-stop: one invocation readies the environment."""
    parser = argparse.ArgumentParser(description="Download the native static libraries and runtime resources the local Go dev server needs")
    parser.add_argument("--china-mirrors", action="store_true", help="Use China-accessible mirrors for downloads")
    parser.add_argument("--infinity-only", metavar="TAG", help="Install only the specified Infinity development package")
    parser.add_argument(
        "--target-os",
        default=os.environ.get("RAGFLOW_TARGET_OS"),
        help="Override the target GOOS (linux/darwin). Defaults to host.",
    )
    parser.add_argument(
        "--target-arch",
        default=os.environ.get("RAGFLOW_TARGET_ARCH"),
        help="Override the target GOARCH (amd64/arm64). Defaults to host.",
    )
    args = parser.parse_args()
    if args.china_mirrors:
        os.environ["GH_PROXY"] = "https://gh-proxy.com/"

    goos, goarch = host_platform(args.target_os, args.target_arch)
    if not args.infinity_only:
        print(f"Target platform: {goos}/{goarch}")
        # Validate the ORT variant before downloading anything.
        requested_variant = requested_ort_variant()
    if args.infinity_only or (goos, goarch) in INFINITY_PACKAGE_ARCHES:
        try:
            tag = args.infinity_only or os.environ.get("RAGFLOW_INFINITY_VERSION") or _native_lib_version(REPO_ROOT, "infinity_release_tag")
            target = download_infinity_dev(tag, goos, goarch)
        except (OSError, RuntimeError, ValueError, requests.RequestException, subprocess.CalledProcessError, tarfile.TarError) as exc:
            parser.exit(1, f"Infinity development package: {exc}\n")
        print(f"Infinity development package ready at {target}")
    if args.infinity_only:
        return
    ort_zip = ort_asset_name(ORT_VERSION, ort_target(goos, goarch))
    # The bundled zip always contains the minimal archive, so extraction still
    # targets the minimal dir; `variant_dir` is the one an accelerated build
    # links and therefore expects to find pre-staged in the cache.
    ort_dir = ort_normalized_dir(ORT_VERSION, goos, goarch)
    variant_dir = ort_normalized_dir(ORT_VERSION, goos, goarch, requested_variant)

    # Anchor the downloaded archives to deps/ regardless of the
    # caller's working directory (build.sh invokes this from the repo root).
    ensure_deps_dir()
    os.chdir(RAGFLOW_DEPS_DIR)

    # ONNX Runtime archive (+ checksum sidecar), then the other native archives.
    ort_sha = _download_ort_archive(os.path.join(RAGFLOW_DEPS_DIR, ort_zip), goos, goarch)
    download_native_archives(goos, goarch)

    # Extract native static libraries to ~/ragflow-native-libs for the Go build.
    # Ensures build.sh can find them without network access. Each lands under a
    # version-keyed subdir (v<version>/) so a mounted cache can hold several
    # versions at once; see extract_native_lib(). A lib whose cache dir is
    # already provisioned is skipped entirely (download_native_archives already
    # avoided re-fetching it), so a pre-baked native-libs cache is a no-op here.
    for subdir, _url, archive, dir_version, required_files, stamp_version, stamp_format in native_lib_specs(goos, goarch):
        target = os.path.join(native_libs_dir(), subdir, dir_version)
        platform = (goos, goarch) if subdir == "pdfium-static" else None
        archive_hash = _sha256_of(archive) if platform is not None and os.path.isfile(archive) else None
        if native_lib_provisioned(target, required_files, stamp_version, stamp_format, platform=platform, archive_hash=archive_hash):
            print(f"  ✓ {subdir} {dir_version} already provisioned at {target}; skipping extraction")
            continue
        archive_path = os.path.join(RAGFLOW_DEPS_DIR, archive)
        extract_native_lib(
            archive_path,
            subdir,
            dir_version,
            required_files,
            stamp_version,
            stamp_format,
            platform=platform,
        )

    ort_archive_path = os.path.join(RAGFLOW_DEPS_DIR, ort_zip)
    ort_static_dir = os.path.join(native_libs_dir(), "onnxruntime", "static_lib")
    ort_ready = extract_onnxruntime(ort_static_dir, ort_archive_path, ort_dir, archive_sha=ort_sha)
    if not ort_ready and not os.path.isfile(ort_archive_path):
        # A concurrent prune can remove a cache hit between download skip and extraction.
        ort_sha = _download_ort_archive(ort_archive_path, goos, goarch)
        ort_ready = extract_onnxruntime(ort_static_dir, ort_archive_path, ort_dir, archive_sha=ort_sha)
    if not ort_ready:
        # The archive was not downloaded or failed to extract, so no .a landed.
        # Fail loud instead of exiting 0: build.sh's ORT guard would otherwise
        # reject the build later with a less actionable message, and a missing
        # .a left here is exactly the "silent green" this split must prevent.
        print(
            f"  ERROR: ONNX Runtime static archives for {ort_dir} were not "
            f"extracted to {os.path.join(native_libs_dir(), 'onnxruntime', 'static_lib')}. "
            f"Check the download above; build.sh will refuse to link without them."
            + (f" The {requested_variant} build also needs the full archive at {variant_dir}; the bundled installer does not produce it, so pre-stage it manually." if variant_dir != ort_dir else ""),
            file=sys.stderr,
        )
        sys.exit(1)

    # ONNX Runtime is statically linked into the server binary, so there is no
    # runtime .so to surface. Log where build.sh (ONNXRUNTIME_STATIC_PREFIX) will
    # find the archives — the .a files live under
    # ~/ragflow-native-libs/onnxruntime/static_lib. The in-process backend
    # resolves OrtGetApiBase via dlopen(NULL); there is no dynamic .so fallback.
    ort_static_dir = os.path.join(native_libs_dir(), "onnxruntime", "static_lib")
    ort_a_files = [os.path.join(root, f) for root, _, files in os.walk(ort_static_dir) for f in files if f.endswith(".a")]
    if ort_a_files:
        print(f"  ✓ onnxruntime static archives ready: {len(ort_a_files)} .a under {ort_static_dir}")
    else:
        print(f"  ERROR: ONNX Runtime .a files still missing under {ort_static_dir} after extraction; build.sh will refuse to link.", file=sys.stderr)
        sys.exit(1)

    _run_ee_native_downloads(goos, goarch)

    # The Go server also needs the runtime resources (cl100k BPE table, the
    # DeepDoc .ort weights for in-process PDF/table parsing, the embedding
    # tokenizer assets for token counting) to actually RUN and ingest — not
    # just link. Fetch them here too so a local developer runs THIS script
    # once and the environment is ready.
    print("== cl100k_base.tiktoken ==")
    download_cl100k()
    print("== DeepDoc models ==")
    download_go_models(args.china_mirrors)
    print("== tokenizer assets ==")
    download_tokenizer_assets(args.china_mirrors)

    print()
    print(f"✓ Native build libraries ready under {native_libs_dir()}/")
    print("  Run: bash build.sh (it will find them without network access).")
    print("  Runtime resources (cl100k / DeepDoc .ort / tokenizer) are also in place,")
    print("  so the local Go server is ready to build, run, parse and count tokens.")


if __name__ == "__main__":
    main()
