Follow `AGENTS.md`. Local additions:

- Edit files with the Edit/Write tools only. No python/sed/heredoc scripts to modify files.
- Always verify changes yourself against the real thing (tests, running app, live API). No hacks, mocks standing in for live checks, or "user please check". If no endpoint exists to observe the result, add one (via a sub-agent if useful), rebuild/restart, and check live.
- `.env` may be sourced (`set -a; . ./.env; set +a`) to run checks, but never printed.
- Never read `.env` / `docker/.env` (cat, grep, source-and-print). Override compose vars via shell env, e.g. `RAGFLOW_IMAGE=... docker compose`.
- Go changes need an image rebuild; restart alone runs old code. Build: `docker build --build-arg TARGETARCH=arm64 --build-arg VERSION_SUFFIX=local-<yyyymmdd-hhmm> -t ragflow:local-<yyyymmdd-hhmm> .` (empty `TARGETARCH` breaks the build), then `cd docker && RAGFLOW_IMAGE=<tag> docker compose --profile cpu up -d ragflow-cpu`.
- If `bash build.sh --test` fails on missing native libs, `CGO_ENABLED=0 go test ./internal/entity/models/` is enough for that package.
- Azure OpenAI/DIAL list-models: context = `limits.max_total_tokens`, else `max_prompt_tokens`; max output = `max_completion_tokens`. Never derive total as prompt+completion.
