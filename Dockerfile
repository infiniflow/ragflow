ARG TARGETARCH

# Multi-arch runner base images. The amd64 build reuses the published
# infiniflow/github_action_runner:latest; the arm64 build uses
# myfbee/github-runner:arm64 (built from the github-runner-dockerfile for
# linux/arm64). Selecting via TARGETARCH lets a single Dockerfile build natively
# on either platform (or as one multi-arch image with
# --platform linux/amd64,linux/arm64). BuildKit only resolves the alias stage
# that matches the target platform, so a single-arch build never requires both
# runner images to be present.
FROM infiniflow/github_action_runner:latest      AS runner-amd64
FROM infiniflow/github_action_runner:latest-arm64 AS runner-arm64

# base stage
FROM ubuntu:24.04 AS base
USER root
SHELL ["/bin/bash", "-c"]

ARG NEED_MIRROR=1

#Optional parameter
#NEED_MIRROR=1 (the default) points apt at mirrors.aliyun.com and clones the resource
#repository from gitee. Set NEED_MIRROR=0 to use the upstream origins instead.
#GITEE_TOKEN is optional: gitee only needs it when it stops serving the repository
#anonymously.
ARG GITEE_TOKEN

WORKDIR /ragflow

# copy models downloaded via download_deps.py
# layout.laws/manual/paper.onnx are byte-identical to layout.onnx, so we
# exclude them from the tar extract and symlink them to layout.onnx instead,
# saving ~219MB in the image.
RUN mkdir -p /ragflow/internal/rag/res/deepdoc /root/.ragflow
RUN --mount=type=bind,from=infiniflow/ragflow_deps:latest,source=/huggingface.co,target=/huggingface.co \
    tar --exclude='.*' \
        --exclude='layout.laws.onnx' \
        --exclude='layout.manual.onnx' \
        --exclude='layout.paper.onnx' \
        --exclude='layout.onnx' \
        --exclude='det.onnx' \
        --exclude='rec.onnx' \
        --exclude='tsr.onnx' \
        --exclude='layout.laws.ort' \
        --exclude='layout.manual.ort' \
        --exclude='layout.paper.ort' \
        -cf - \
        /huggingface.co/InfiniFlow/deepdoc \
        | tar -xf - --strip-components=3 -C /ragflow/internal/rag/res/deepdoc && \
    #ln -s layout.onnx /ragflow/internal/rag/res/deepdoc/layout.laws.onnx && \
    #ln -s layout.onnx /ragflow/internal/rag/res/deepdoc/layout.manual.onnx && \
    #ln -s layout.onnx /ragflow/internal/rag/res/deepdoc/layout.paper.onnx
    ln -s layout.ort /ragflow/internal/rag/res/deepdoc/layout.laws.ort && \
    ln -s layout.ort /ragflow/internal/rag/res/deepdoc/layout.manual.ort && \
    ln -s layout.ort /ragflow/internal/rag/res/deepdoc/layout.paper.ort

# Copy the cl100k_base BPE table used by the Go tokenizer (tiktoken-go
# cl100k_base). The deps image ships it at its root; the Go image previously
# mounted only /huggingface.co and omitted this file, so NumTokensFromString
# silently returned 0. localBpeLoader resolves it from <workdir>/deps/,
# so dropping it here makes the table load offline at startup (see
# InitCL100KEncoder fail-fast guard).
RUN --mount=type=bind,from=infiniflow/ragflow_deps:latest,source=/cl100k_base.tiktoken,target=/tmp/cl100k_base.tiktoken \
    mkdir -p /ragflow/deps && \
    cp /tmp/cl100k_base.tiktoken /ragflow/deps/cl100k_base.tiktoken

# Embedding tokenizer assets for the Go counters (internal/tokenizer). Same story as
# the cl100k table above: the deps image carries them and the Go image has to put them
# where the loaders search (<workdir>/deps/huggingface.co/<repo>/<file>). A
# missing asset FAILS THE BUILD here rather than shipping an image where every tagged
# model silently counts with the calibrated cl100k estimate. The tokenizer.json files
# that exist only as cross-check oracles are deliberately not shipped.
RUN --mount=type=bind,from=infiniflow/ragflow_deps:latest,source=/huggingface.co,target=/huggingface.co \
    for asset in \
        BAAI/bge-m3/sentencepiece.bpe.model \
        BAAI/bge-large-en-v1.5/vocab.txt \
        Qwen/Qwen3-Embedding-0.6B/tokenizer.json \
        intfloat/e5-mistral-7b-instruct/tokenizer.json ; do \
        if [ -f "/huggingface.co/$asset" ]; then \
            mkdir -p "/ragflow/deps/huggingface.co/$(dirname "$asset")" && \
            cp "/huggingface.co/$asset" "/ragflow/deps/huggingface.co/$asset" ; \
        else \
            echo "ERROR: tokenizer asset $asset is missing from the infiniflow/ragflow_deps image; this image would count with the calibrated estimate instead of the model's own tokenizer" >&2 ; \
            exit 1 ; \
        fi ; \
    done

ENV DEBIAN_FRONTEND=noninteractive

# The Noto Sans CJK SC font is now pre-baked into infiniflow/ragflow_deps:latest
# (downloaded + verified by deps/download_deps.py) instead of being curl'd from
# GitHub at main-image build time. gopdf reads it at runtime from
# /usr/local/share/fonts/truetype/noto/NotoSansCJKsc-VF.ttf (pdf_writer.go).
RUN --mount=type=bind,from=infiniflow/ragflow_deps:latest,source=/NotoSansCJKsc-VF.ttf,target=/tmp/NotoSansCJKsc-VF.ttf \
    mkdir -p /usr/local/share/fonts/truetype/noto && \
    cp /tmp/NotoSansCJKsc-VF.ttf /usr/local/share/fonts/truetype/noto/NotoSansCJKsc-VF.ttf

# Setup apt
#
# The package indexes and the downloaded .deb files live in cache mounts, so the
# later apt steps in this stage reuse them instead of fetching them again. Because
# both directories are cache mounts, nothing from them is committed to the image
# and no cleanup is needed at the end of a step; an `apt-get clean` would empty the
# archives cache and defeat the reuse.
RUN --mount=type=cache,id=ragflow_apt,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,id=ragflow_apt_lists,target=/var/lib/apt/lists,sharing=locked \
    if [ "$NEED_MIRROR" == "1" ]; then \
        # CI runners may inject a proxy whose TLS certificate is not trusted inside
        # the fresh Ubuntu base image yet. Keep the Ubuntu mirror on HTTP here so
        # the mirror switch remains usable before the full CA store is available.
        sed -i 's|http://archive.ubuntu.com/ubuntu|http://mirrors.aliyun.com/ubuntu|g' /etc/apt/sources.list.d/ubuntu.sources; \
        sed -i 's|http://security.ubuntu.com/ubuntu|http://mirrors.aliyun.com/ubuntu|g' /etc/apt/sources.list.d/ubuntu.sources; \
    fi; \
    rm -f /etc/apt/apt.conf.d/docker-clean && \
    echo 'Binary::apt::APT::Keep-Downloaded-Packages "true";' > /etc/apt/apt.conf.d/keep-cache && \
    chmod 1777 /tmp && \
    apt update && \
    apt --no-install-recommends install -y ca-certificates curl vim unzip iproute2 fonts-dejavu fonts-crosextra-carlito fonts-liberation fontconfig && \
    fc-cache -f

# Download resource from GitHub to /usr/share/infinity
# Ship only the directories required by the runtime tokenizer:
#   rag     - base analyzer dictionaries (mandatory)
#   opencc  - Traditional/Simplified Chinese conversion
#   wordnet - WordNet resources
RUN --mount=type=cache,id=ragflow_apt,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,id=ragflow_apt_lists,target=/var/lib/apt/lists,sharing=locked \
    apt-get update && \
    apt-get install -y --no-install-recommends git && \
    mkdir -p /usr/share/infinity/resource && \
    if [ "$NEED_MIRROR" == "1" ]; then \
        # Mirror mode means the GitHub origin is slow or unreachable from here, so take
        # the domestic mirror. GITEE_TOKEN is optional: it is only needed if gitee
        # stops serving the repository anonymously.
        repo="https://gitee.com/infiniflow/resource"; \
        if [ -n "$GITEE_TOKEN" ]; then \
            repo="https://oauth2:${GITEE_TOKEN}@gitee.com/infiniflow/resource"; \
        fi; \
    else \
        repo="https://github.com/infiniflow/resource.git"; \
    fi && \
    git clone --depth 1 --single-branch "$repo" /tmp/resource && \
    for d in rag opencc wordnet; do \
        cp -r "/tmp/resource/$d" /usr/share/infinity/resource/; \
    done && \
    rm -rf /tmp/resource && \
    apt-get purge -y git && \
    apt-get autoremove -y

ARG NGINX_VERSION=1.31.10-1~noble
RUN --mount=type=cache,id=ragflow_apt,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,id=ragflow_apt_lists,target=/var/lib/apt/lists,sharing=locked \
    apt -o Acquire::Retries=5 update && \
    apt -o Acquire::Retries=5 install -y --no-install-recommends gnupg && \
    mkdir -p /etc/apt/keyrings && \
    curl --retry 5 --retry-delay 2 --retry-all-errors -fsSL https://nginx.org/keys/nginx_signing.key | gpg --dearmor -o /etc/apt/keyrings/nginx-archive-keyring.gpg && \
    echo "deb [signed-by=/etc/apt/keyrings/nginx-archive-keyring.gpg] https://nginx.org/packages/mainline/ubuntu/ noble nginx" > /etc/apt/sources.list.d/nginx.list && \
    apt -o Acquire::Retries=5 update && \
    apt -o Acquire::Retries=5 install -y --no-install-recommends nginx=${NGINX_VERSION} && \
    apt-mark hold nginx && \
    apt-get purge -y gnupg && \
    apt-get autoremove -y


# ── web-builder stage ──

FROM runner-${TARGETARCH} AS web-builder
USER root

WORKDIR /ragflow


# Install frontend dependencies — depends only on package manifests so
# web source / docs changes don't invalidate this layer.
COPY web/package.json web/package-lock.json web/.npmrc ./web/
RUN --mount=type=cache,id=ragflow_npm,target=/root/.npm,sharing=locked \
    cd web && NODE_OPTIONS="--max-old-space-size=8192" npm install

# Copy full web source and docs for the frontend build.
COPY web web
COPY docs docs
RUN --mount=type=cache,id=ragflow_npm,target=/root/.npm,sharing=locked \
    cd web && NODE_OPTIONS="--max-old-space-size=8192" VITE_BUILD_SOURCEMAP=false VITE_MINIFY=esbuild npm run build

# Stamp the build version into /ragflow/VERSION. Requires git, which must be
# preinstalled in the github_action_runner base image (the former apt-get install
# git step was removed), and the host .git tree bound in at build time.
RUN --mount=type=bind,source=.git,target=/ragflow/.git \
    version_info=$(git describe --tags --match=v* --first-parent --always) && \
    echo "$version_info" > /ragflow/VERSION



# Native static-lib cache supplied by CI as a named build context
# (--build-context native-libs=<host cache dir>). Named contexts take priority
# over stages, so the host cache wins when passed. With no context this empty
# stage keeps go-builder's bind mount valid and build.sh falls back to its
# auto-download path — local builds and the GitHub-hosted release builds have
# no mounted cache.
FROM scratch AS native-libs

# ── go-builder stage ──
FROM runner-${TARGETARCH} AS go-builder
USER root
SHELL ["/bin/bash", "-c"]
WORKDIR /ragflow

# Pin GOMODCACHE/GOCACHE to the BuildKit cache-mount paths for the whole stage.
# Without this, the `GOMODCACHE=... GOCACHE=...` prefix on the RUN lines below only
# applies to the command before `&&`, so `./build.sh --go` (the command after `&&`)
# falls back to the default /root/go/pkg/mod and re-downloads every module that
# `go mod download` already fetched. Exporting them as ENV makes every go command in
# this stage — including the `go build` inside build.sh — share the same persistent
# cache mount, so the download happens once and is reused across builds (the CI
# runner shares the host Docker daemon, so the mount persists across jobs/replicas).
ENV GOMODCACHE=/root/.cache/gomod GOCACHE=/root/.cache/gobuild

# GOPROXY is overridable via --build-arg. CI passes a proxy that is reliable
# from GitHub runners (e.g. proxy.golang.org); the default keeps goproxy.cn
# first for developers behind the GFW. Both `go mod download` below and the
# `go build` inside build.sh inherit this ENV.
ARG GOPROXY
ENV GOPROXY="${GOPROXY:-https://goproxy.cn,https://proxy.golang.org,direct}"

# Cache Go modules BEFORE copying source (mirrors the Dockerfile_ci fix):
# copy only the manifests, download the full module graph into a persistent
# BuildKit cache mount, then bring in source. GOMODCACHE/GOCACHE are pinned to the
# mounted paths so `go mod download` and `build.sh --go` share the same cache and
# dependencies are never re-fetched when only source changes.
COPY go.mod go.sum ./
# Retry the module download: Go module proxies occasionally drop the HTTP/2
# connection (GOAWAY) mid-transfer, which is transient and recovers on retry.
# Exit nonzero if all attempts fail, so the build fails fast instead of
# continuing with an incomplete module cache (which would surface later in
# build.sh as a confusing missing-dependency error).
RUN --mount=type=cache,id=ragflow_gomod,target=/root/.cache/gomod,sharing=locked \
    --mount=type=cache,id=ragflow_gobuild,target=/root/.cache/gobuild \
    ok=0; \
    for i in 1 2 3 4 5; do \
      if go mod download; then ok=1; break; fi; \
      echo "go mod download attempt $i failed, retrying in 5s" >&2; \
      [ "$i" -lt 5 ] && sleep 5; \
    done; \
    if [ "$ok" -ne 1 ]; then echo "go mod download failed after 5 attempts" >&2; exit 1; fi

COPY internal internal
COPY cmd cmd
COPY build.sh build_ee.sh ./
COPY tools/scripts tools/scripts
COPY Dockerfile ./

# ONNX Runtime static archives are provisioned by build.sh from the versioned
# user cache at ONNXRUNTIME_STATIC_PREFIX (${RAGFLOW_NATIVE_LIBS_DIR:-$HOME/
# ragflow-native-libs}/onnxruntime/static_lib). There is NO /opt pre-bake: CI
# supplies the host cache as a named build context (--build-context
# native-libs=<dir>), and builds without a host cache let build.sh fall back to
# _ensure_native_libs_installed, which runs `uv run
# tools/scripts/download_dev_deps.py`. That downloader fetches the native
# archives on demand and self-creates its deps/ workdir when absent (see
# download_dev_deps.py::ensure_deps_dir), so it no longer crashes on a bare
# go-builder checkout. These .a files are consumed at link time only and do NOT
# enter the final image (only the compiled /ragflow/bin is COPY --from=go-builder).
# ARG ORT_VERSION stays because build.sh's check_ort_version_consistency greps it
# to cross-check the pinned ORT release against internal/common/environments.go.
ARG ORT_VERSION=1.29.0

# CI sets this to 1 so a missing --build-context fails instead of silently
# falling back to downloading the native archives from GitHub.
ARG NATIVE_LIBS_REQUIRED=0

RUN git config --global safe.directory "*" && \
    cd /ragflow && ./build.sh --cpp

# type=bind is read-only by default, but a partial cache is fine: build.sh fills
# any missing version-keyed archive via its controlled auto-download into
# RAGFLOW_NATIVE_LIBS_DIR. rw lets that downloader complete the cache inside
# this RUN. Writes are discarded when the RUN finishes and never enter the image
# layer; the named context is a copy of the host dir, so the runner's cache is
# unaffected. Only /ragflow/bin is copied into the production stage.
RUN --mount=type=cache,id=ragflow_gomod,target=/root/.cache/gomod,sharing=locked \
    --mount=type=cache,id=ragflow_gobuild,target=/root/.cache/gobuild \
    --mount=type=bind,from=native-libs,target=/ragflow/.native-libs,rw \
    set -euo pipefail; \
    export GOMODCACHE=/root/.cache/gomod GOCACHE=/root/.cache/gobuild; \
    git config --global safe.directory "*"; \
    NATIVE_LIBS_CONTEXT_PASSED=1; \
    for lib in office_oxide pdfium-static pdf_oxide onnxruntime; do \
      [ -d "/ragflow/.native-libs/${lib}" ] || NATIVE_LIBS_CONTEXT_PASSED=0; \
    done; \
    if [ "${NATIVE_LIBS_CONTEXT_PASSED}" = "1" ]; then \
      export RAGFLOW_NATIVE_LIBS_DIR=/ragflow/.native-libs; \
    elif [ "${NATIVE_LIBS_REQUIRED:-0}" = "1" ]; then \
      echo "ERROR: --build-context native-libs=<host cache dir> was not passed." >&2; \
      echo "       Re-run with the native static-lib cache from the build host." >&2; \
      exit 1; \
    else \
      export RAGFLOW_NATIVE_LIBS_DIR=/root/ragflow-native-libs; \
    fi; \
    ./build.sh --go


##### production stage
FROM base AS production
USER root

WORKDIR /ragflow

# Copy the compiled Go backend binaries (set exec bits at copy time to avoid a redundant chmod layer)
COPY --from=go-builder --chmod=755 /ragflow/bin/ragflow_server /ragflow/bin/ragflow_server

ENV PYTHONPATH=/ragflow/

COPY docker/service_conf.yaml.template ./conf/service_conf.yaml.template
COPY --chmod=755 docker/entrypoint*.sh ./

# Copy nginx configuration for frontend serving
RUN mkdir -p /etc/nginx/conf.d /var/log/nginx

COPY docker/nginx/nginx.conf docker/nginx/proxy.conf /etc/nginx/
COPY docker/nginx/ragflow.conf /etc/nginx/conf.d/

RUN rm -f /etc/nginx/sites-enabled/default


COPY conf conf
COPY internal/agent/templates agent/templates
COPY internal/rag/res/ner.json internal/rag/res/synonym.json ./internal/rag/res/

# Wiki page-structure presets read at runtime by the Go backend
# (CompilationTemplateService.LoadWikiPresets).
COPY internal/ingestion/knowledge_compile/templates ./internal/ingestion/knowledge_compile/templates


# Copy compiled web pages
COPY --from=web-builder /ragflow/web/dist /ragflow/web/dist

# Copy version info
COPY --from=web-builder /ragflow/VERSION /ragflow/VERSION

# Set environment variables
ENV HF_ENDPOINT=https://hf-mirror.com

ENTRYPOINT ["./entrypoint.sh"]
