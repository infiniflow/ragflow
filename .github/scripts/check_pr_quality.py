#!/usr/bin/env python3
"""Check PR description writing quality.

The author describes the concrete problem in their own words, concisely.
Bloated descriptions, pasted log/stack dumps, repeated boilerplate, and a
`Summary` left at its template placeholder are rejected. Bug-fix PRs (`fix`
titles) must also explain why the defect occurs in a `Root cause` section and
cite concrete supporting evidence.
"""

import json
import os
import re
import sys

from check_pr_title import title_type

MAX_BODY_CHARS = 8000
MIN_SUMMARY_CHARS = 30
MAX_CODE_BLOCK_LINES = 60
MAX_TOTAL_CODE_LINES = 120
MAX_LINE_CHARS = 2000
MIN_REPEAT_LINE_CHARS = 40
MAX_LINE_REPEATS = 4
MIN_ROOT_CAUSE_CHARS = 30
MIN_ROOT_CAUSE_EVIDENCE_CHARS = 15

CONCRETE_EVIDENCE_RE = re.compile(
    r"""(?x)
    [\w./-]+\.[A-Za-z0-9]+:\d+     # path/file.ext:line
    |\#L\d+                        # GitHub line anchor
    |https?://\S+                  # link
    |`[^`\n]+`                     # inline code: symbol, test name or command
    |^[ \t]*```                    # fenced block
    |\bTest[A-Z]\w*                # Go test name
    |\b[0-9a-f]{7,40}\b            # commit sha
    """,
    re.MULTILINE,
)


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


def section_text(body, heading):
    """Content of a heading section, with template comments removed."""
    visible = strip_html_comments(body)
    match = re.search(
        rf"(?ms)^#{{2,6}}\s+{re.escape(heading)}\b[^\n]*$(.*?)(?=^#{{2,6}}\s|\Z)",
        visible,
    )
    if not match:
        return ""
    return match.group(1).strip()


def summary_text(body):
    """Content of the `Summary` section, with template comments removed."""
    return section_text(body, "Summary")


def labelled_field(section, label):
    """Content of a `Label: value` field inside a section."""
    match = re.search(
        rf"(?ims)^[ \t]*(?:[-*+][ \t]+)?(?:\*\*)?{re.escape(label)}(?:\*\*)?[ \t]*:[ \t]*"
        r"(.*?)(?=^[ \t]*(?:[-*+][ \t]+)?(?:\*\*)?(?:Root cause|Evidence)(?:\*\*)?[ \t]*:|\Z)",
        section,
    )
    return match.group(1).strip() if match else ""


def is_bugfix_title(title):
    return title_type((title or "").strip()) == "fix"


def validate_root_cause(body):
    """Validate the root-cause explanation required for bug-fix PRs."""
    section = section_text(body, "Root cause")
    if not section:
        return [("bug-fix PRs must include a `Root cause` section explaining why the defect occurs - describing its symptoms or triggering conditions is not enough")]
    problems = []
    cause = labelled_field(section, "Root cause")
    if len(cause) < MIN_ROOT_CAUSE_CHARS:
        problems.append("the `Root cause` field is missing or too short - identify the underlying cause (the faulty logic or state, not just the symptom) in at least a sentence")
    evidence = labelled_field(section, "Evidence")
    if len(evidence) < MIN_ROOT_CAUSE_EVIDENCE_CHARS:
        problems.append("the `Root cause` section must include supporting `Evidence` - cite the failing test, trace or log line, debugger observation, `file:line`, or introducing commit")
    elif not CONCRETE_EVIDENCE_RE.search(evidence):
        problems.append("the root-cause `Evidence` is not concrete - reference a `file:line`, test, command or log excerpt, or commit rather than only asserting the cause")
    return problems


def validate_body(body, title=""):
    """Return a list of human-readable problems (empty when the body is fine)."""
    problems = []
    plain = strip_html_comments(body).strip()
    if not plain:
        return ["the description is empty or contains only template comments - state the problem in your own words"]

    if len(summary_text(body)) < MIN_SUMMARY_CHARS:
        problems.append("the `Summary` section has no real content - state the root cause or the user-visible problem and why this fix is correct, in at least a sentence or two")
    if is_bugfix_title(title):
        problems.extend(validate_root_cause(body))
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
        return 0

    problems = validate_body(pull_request.get("body") or "", pull_request.get("title") or "")
    if problems:
        workflow_error("PR description below the writing bar: " + "; ".join(problems))
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
