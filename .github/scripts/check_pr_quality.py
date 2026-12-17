#!/usr/bin/env python3
"""Check PR description writing quality.

The author describes the concrete problem in their own words, concisely.
Bloated descriptions, pasted log/stack dumps, repeated boilerplate, and a
`Summary` left at its template placeholder are rejected.

Reads the payload from `GITHUB_EVENT_PATH`, writes `quality` = valid/invalid and
`problems` to `GITHUB_OUTPUT`. Exits non-zero when the description is below the
bar. Stdlib only.
"""

import json
import os
import re
import sys
import uuid

MAX_BODY_CHARS = 8000
MIN_SUMMARY_CHARS = 30
MAX_CODE_BLOCK_LINES = 60
MAX_TOTAL_CODE_LINES = 120
MAX_LINE_CHARS = 2000
MIN_REPEAT_LINE_CHARS = 40
MAX_LINE_REPEATS = 4


def strip_html_comments(text):
    return re.sub(r"<!--.*?-->", "", text, flags=re.DOTALL)


def code_block_stats(text):
    """Return (longest fenced block in lines, total fenced lines)."""
    longest = 0
    total = 0
    current = 0
    fence_char = None
    fence_len = 0
    for line in text.splitlines():
        stripped = line.strip()
        match = re.match(r"(`{3,}|~{3,})", stripped)
        if match:
            marker = match.group(1)
            if fence_char is None:
                fence_char = marker[0]
                fence_len = len(marker)
                current = 0
                continue
            if marker[0] == fence_char and len(marker) >= fence_len and stripped == marker:
                longest = max(longest, current)
                total += current
                current = 0
                fence_char = None
                continue
        if fence_char is not None:
            current += 1
    if fence_char is not None:  # an unterminated fence still counts as a dump
        longest = max(longest, current)
        total += current
    return longest, total


def repeated_lines(text):
    counts = {}
    for raw in text.splitlines():
        line = raw.strip()
        if len(line) < MIN_REPEAT_LINE_CHARS:
            continue
        counts[line] = counts.get(line, 0) + 1
    return [line for line, n in counts.items() if n >= MAX_LINE_REPEATS]


def summary_text(body):
    """Content of the `Summary` section, with template comments removed."""
    visible = strip_html_comments(body)
    match = re.search(r"(?ms)^#{2,6}\s+Summary\s*$(.*?)(?=^#{2,6}\s|\Z)", visible)
    if not match:
        return ""
    return match.group(1).strip()


def validate_body(body):
    """Return a list of human-readable problems (empty when the body is fine)."""
    problems = []
    plain = strip_html_comments(body).strip()
    if not plain:
        return ["the description is empty or contains only template comments - state the problem in your own words"]

    if len(summary_text(body)) < MIN_SUMMARY_CHARS:
        problems.append("the `Summary` section has no real content - state the root cause or the user-visible problem and why this fix is correct, in at least a sentence or two")
    if len(body) > MAX_BODY_CHARS:
        problems.append(f"the description is {len(body)} characters (limit {MAX_BODY_CHARS}) - long generated essays are not reviewable; keep only what a human needs to understand the change")

    longest, total = code_block_stats(body)
    if longest > MAX_CODE_BLOCK_LINES or total > MAX_TOTAL_CODE_LINES:
        problems.append(
            f"large pasted blocks detected (longest {longest} lines, total {total} lines; "
            f"limits {MAX_CODE_BLOCK_LINES}/{MAX_TOTAL_CODE_LINES}) - move logs and stack traces to a gist or attach them as a file and keep the description short"
        )
    if any(len(line) > MAX_LINE_CHARS for line in body.splitlines()):
        problems.append(f"a single line longer than {MAX_LINE_CHARS} characters was found - this looks like a pasted dump; attach it as a file instead")

    dups = repeated_lines(body)
    if dups:
        problems.append(f"the same sentence appears {MAX_LINE_REPEATS}+ times - repeated boilerplate is a sign of unfiltered generated output")
    return problems


def write_output(name, value):
    path = os.environ.get("GITHUB_OUTPUT")
    if not path:
        return
    delimiter = f"ghadelimiter_{uuid.uuid4().hex}"
    with open(path, "a", encoding="utf-8") as output:
        output.write(f"{name}<<{delimiter}\n{value}\n{delimiter}\n")


def workflow_error(message):
    escaped = message.replace("%", "%25").replace("\r", "%0D").replace("\n", "%0A")
    print(f"::error::{escaped}")


def main():
    event_path = os.environ.get("GITHUB_EVENT_PATH")
    if not event_path:
        raise RuntimeError("GITHUB_EVENT_PATH is not set")
    with open(event_path, encoding="utf-8") as event_file:
        event = json.load(event_file)

    pull_request = event["pull_request"]
    if pull_request.get("draft"):
        print("draft PR; skipping the quality check")
        write_output("quality", "valid")
        return 0

    problems = validate_body(pull_request.get("body") or "")
    write_output("quality", "invalid" if problems else "valid")
    if problems:
        write_output("problems", "\n".join("- " + p for p in problems))
        workflow_error("PR description below the writing bar: " + "; ".join(problems))
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
