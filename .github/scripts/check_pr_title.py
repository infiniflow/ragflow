#!/usr/bin/env python3
"""Semantic PR title check.

A PR title must be `<type>(<scope>): <summary>`, where `<type>` is one of the
allowed kinds and `<scope>` is optional and lowercase.
"""

import json
import os
import re
import sys

TYPES = ("feat", "fix", "perf", "refactor", "test", "ci", "docs", "chore")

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


def title_type(title):
    """Return the semantic type of a PR title, or None when it does not match."""
    match = TITLE_RE.match(title or "")
    return match.group("type") if match else None


def main():
    event_path = os.environ.get("GITHUB_EVENT_PATH")
    if not event_path:
        raise RuntimeError("GITHUB_EVENT_PATH is not set")
    with open(event_path, encoding="utf-8") as event_file:
        event = json.load(event_file)

    pull_request = event["pull_request"]
    title = pull_request.get("title") or ""
    draft = bool(pull_request.get("draft"))

    if not TITLE_RE.match(title):
        if draft:
            print("draft PR with a non-semantic title; skipping")
            return 0
        print(f"::error::PR title is not semantic: {title}")
        print(GUIDANCE)
        return 1

    return 0


if __name__ == "__main__":
    sys.exit(main())
