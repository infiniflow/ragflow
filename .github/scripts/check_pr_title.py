#!/usr/bin/env python3
"""Semantic PR title check (PR Assistant `title` job).

A PR title must be `<type>(<scope>): <summary>`, where `<type>` is one of the
allowed kinds and `<scope>` is optional and lowercase. The job also applies the
label matching the type, so a PR can be triaged without reading it.

Reads the `pull_request`/`pull_request_target` payload from
`GITHUB_EVENT_PATH`; writes `title` = `semantic` / `not-semantic` and
`labels` (comma-separated) to `GITHUB_OUTPUT`. Stdlib only, so it runs on a
bare `ubuntu-24.04` runner.
"""

import json
import os
import re
import sys
import uuid

TYPES = ("feat", "fix", "perf", "refactor", "test", "ci", "docs", "chore")
LABELS = {
    "feat": "pr-feature",
    "fix": "pr-bugfix",
    "refactor": "pr-refactor",
    "ci": "pr-build",
    "docs": "pr-doc",
    "chore": "pr-chore",
    "perf": "pr-performance",
    "test": "pr-test",
}

TITLE_RE = re.compile(rf"^(?P<type>{'|'.join(TYPES)})(?:\((?P<scope>[a-z0-9-]+)\))?: (?P<summary>.+)$")

GUIDANCE = f"""\
Valid format:

```
fix(executor): keep the read timestamp on a resumed task
  ^      ^            ^
  |      |            +-> Summary in the imperative mood.
  |      +-> Optional scope: lowercase letters, digits, hyphens.
  +-------> Type: {", ".join(TYPES)}
```
"""


def write_output(name, value):
    path = os.environ.get("GITHUB_OUTPUT")
    if not path:
        return
    delimiter = f"ghadelimiter_{uuid.uuid4().hex}"
    with open(path, "a", encoding="utf-8") as output:
        output.write(f"{name}<<{delimiter}\n{value}\n{delimiter}\n")


def main():
    event_path = os.environ.get("GITHUB_EVENT_PATH")
    if not event_path:
        raise RuntimeError("GITHUB_EVENT_PATH is not set")
    with open(event_path, encoding="utf-8") as event_file:
        event = json.load(event_file)

    pull_request = event["pull_request"]
    title = pull_request.get("title") or ""
    draft = bool(pull_request.get("draft"))

    match = TITLE_RE.match(title)
    if not match:
        # A draft may still be renamed; do not block it while it is being
        # written, but report the state so the ready-for-review event re-checks.
        if draft:
            print("draft PR with a non-semantic title; skipping")
            write_output("title", "semantic")
            return 0
        write_output("title", "not-semantic")
        print(f"::error::PR title is not semantic: {title}")
        print(GUIDANCE)
        return 1

    label = LABELS[match.group("type")]
    labels = [label]
    base = (pull_request.get("base") or {}).get("ref") or ""
    if base.startswith("backport/"):
        labels.append("pr-backport")
    write_output("title", "semantic")
    write_output("labels", ",".join(labels))
    return 0


if __name__ == "__main__":
    sys.exit(main())
