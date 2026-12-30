#!/usr/bin/env python3
"""Unit tests for check_pr_quality.py."""

import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

import check_pr_quality as checker

GOOD = """\
### Summary

The reader took the read timestamp from a thread-local, so a statement that
resumed on another worker saw a stale one and dropped the rows it had just
written. It now travels in a task-local scope.

### Evidence

- [x] Unit Test
"""

GOOD_TEMPLATE = """\
### Summary

The reranker ignored the document metadata filter after a cache hit, so a scoped
query could return chunks from documents the caller had excluded. It now keys
the cache by the filter as well.

### Checklist

- [x] I described the current behavior, not only my change
"""

GOOD_BUGFIX = """\
### Summary

The reranker ignored the document metadata filter after a cache hit, so a scoped
query could return chunks from documents the caller had excluded.

### Current state

- Entry point: `internal/rag/rerank.go`, reached by a scoped query after a cache hit.
- Observed now: the second query with the same text and a different filter returned chunks from document B.
- Expected instead: only chunks from documents allowed by the current filter are returned.
- Traced on `main` at `82722ef34` (`internal/rag/rerank.go:88`). This PR is based on `82722ef34`.

`rerank.go:88` keys the cache by query text only, so a later query with the same text and a different filter reused the first result set; `TestRerankCacheRespectsFilter` fails on main with chunks from document B.

### Evidence this PR achieves its goal

**Regression test**: `TestRerankCacheRespectsFilter` fails without the change and passes with it.

### Checklist

- [x] I described the current behavior, not only my change
"""


def main():
    failures = []

    def expect(name, body, valid, title=""):
        problems = checker.validate_body(body, title)
        got = not problems
        if got == valid:
            print(f"ok   {name}")
        else:
            failures.append(name)
            print(f"FAIL {name} -> {problems!r}")

    expect("a good description passes", GOOD, True)
    expect("the PR template format passes", GOOD_TEMPLATE, True)
    expect("an empty body fails", "", False)
    expect("a body of only comments fails", "<!-- template -->", False)
    expect(
        "a placeholder Summary fails",
        "### Summary\n\n<!-- describe -->\n\n### Checklist\n- [x] Unit Test\n",
        False,
    )
    expect("a one-word Summary fails", "### Summary\n\nfix\n", False)

    long_block = "### Summary\n" + ("A real sentence about the change. " * 4) + "\n```\n"
    long_block += "".join(f"line {i}\n" for i in range(200)) + "```\n"
    expect("a 200-line code block fails", long_block, False)

    tilde_block = "### Summary\n" + ("A real sentence about the change. " * 4) + "\n~~~\n"
    tilde_block += "".join(f"line {i}\n" for i in range(200)) + "~~~\n"
    expect("a 200-line tilde block fails", tilde_block, False)

    expect(
        "a Summary hidden in an HTML comment fails",
        "<!--\n### Summary\nThis explanation is hidden from reviewers.\n-->\n\nVisible description without a Summary.\n",
        False,
    )

    repeated = "### Summary\n" + ("A real sentence about the change. " * 4) + "\n"
    repeated += "this exact sentence is long enough to count as boilerplate\n" * 5
    expect("repeated boilerplate fails", repeated, False)

    oversized = "### Summary\n" + ("A real sentence about the change. " * 4) + "\n"
    oversized += "x" * 9000
    expect("an 9000-char body fails", oversized, False)

    fix_title = "fix(rag): key the rerank cache by filter"
    expect(
        "a bug-fix PR with a complete Current state passes",
        GOOD_BUGFIX,
        True,
        fix_title,
    )
    expect(
        "a bug-fix PR without a Current state section fails",
        GOOD,
        False,
        fix_title,
    )
    expect(
        "a non-bug-fix PR does not need a Current state section",
        GOOD,
        True,
        "feat(rag): add a rerank cache",
    )
    expect(
        "a bug-fix PR with placeholder Current state fails",
        "### Summary\n" + ("A real sentence about the fix. " * 4) + "\n"
        "### Current state\n\n"
        "- Entry point: `...` (handler / CLI command / UI page), reached by `...`\n"
        "- Observed now: `...`\n"
        "- Expected instead: `...`\n"
        "- Traced on `<target-branch>` at `<sha>` (`file:line`). This PR is based on `<sha>`.\n",
        False,
        fix_title,
    )
    expect(
        "a bug-fix PR with symptom-only Current state fails",
        "### Summary\n" + ("A real sentence about the fix. " * 4) + "\n"
        "### Current state\n\nWhen uploading a large PDF, the request returns 500 after 30 seconds and the worker logs a generic failure.\n",
        False,
        fix_title,
    )
    expect(
        "a bug-fix PR with a concrete root cause in Current state passes",
        "### Summary\n" + ("A real sentence about the fix. " * 4) + "\n"
        "### Current state\n\n"
        "The cache key at `internal/rag/rerank.go:88` omits the filter, so a scoped query reuses results built for another filter.\n"
        "`TestRerankCacheRespectsFilter` fails on main with chunks from document B.\n",
        True,
        fix_title,
    )

    if failures:
        print(f"\n{len(failures)} failure(s)")
        return 1
    print("\nall quality checks passed")
    return 0


if __name__ == "__main__":
    sys.exit(main())
