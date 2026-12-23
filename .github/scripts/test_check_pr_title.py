#!/usr/bin/env python3
"""Unit tests for check_pr_title.py.

Run directly (`python3 test_check_pr_title.py`) or through the PR Assistant
workflow. A gate whose own logic is untested is a gate that fails in the wrong
places.
"""

import json
import os
import subprocess
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
SCRIPT = os.path.join(HERE, "check_pr_title.py")


def run(title, draft=False, base="main"):
    payload = {
        "pull_request": {"title": title, "draft": draft, "base": {"ref": base}},
    }
    with tempfile.TemporaryDirectory() as tmp:
        event = os.path.join(tmp, "event.json")
        output = os.path.join(tmp, "output.txt")
        with open(event, "w", encoding="utf-8") as handle:
            json.dump(payload, handle)
        open(output, "w").close()
        env = dict(os.environ, GITHUB_EVENT_PATH=event, GITHUB_OUTPUT=output)
        result = subprocess.run([sys.executable, SCRIPT], check=False, env=env, capture_output=True, text=True)
        outputs = {}
        with open(output, encoding="utf-8") as handle:
            lines = handle.read().split("\n")
        index = 0
        while index < len(lines):
            line = lines[index]
            if "<<" in line:
                key, delimiter = line.split("<<", 1)
                value = []
                index += 1
                while index < len(lines) and lines[index] != delimiter:
                    value.append(lines[index])
                    index += 1
                outputs[key] = "\n".join(value)
            elif "=" in line:
                key, value = line.split("=", 1)
                outputs[key] = value
            index += 1
        return result.returncode, outputs


def main():
    failures = []

    def check(name, condition, detail=""):
        if not condition:
            failures.append(f"{name} {detail}")
            print(f"FAIL {name} {detail}")
        else:
            print(f"ok   {name}")

    code, out = run("fix(retrieval): keep the filter on a cache hit")
    check(
        "accepts a scoped title",
        code == 0 and out.get("labels") == "pr-bugfix",
        str(out),
    )

    code, out = run("feat: add a new retriever")
    check(
        "accepts an unscoped title",
        code == 0 and out.get("labels") == "pr-feature",
        str(out),
    )

    code, out = run("perf(query): faster scan")
    check("accepts perf", code == 0 and out.get("labels") == "pr-performance", str(out))

    code, out = run("update stuff")
    check(
        "rejects a bare title",
        code != 0 and out.get("title") == "not-semantic",
        str(out),
    )

    code, out = run("feature: wrong type")
    check("rejects an unknown type", code != 0, str(out))

    code, out = run("fix(Executor): capitalised scope")
    check("rejects a capitalised scope", code != 0, str(out))

    code, out = run("update stuff", draft=True)
    check("lets a draft through", code == 0 and out.get("title") == "semantic", str(out))

    code, out = run("fix(x): retry", base="backport/0.6")
    check(
        "tags a backport",
        code == 0 and "pr-backport" in out.get("labels", ""),
        str(out),
    )

    if failures:
        print(f"\n{len(failures)} failure(s)")
        return 1
    print("\nall title checks passed")
    return 0


if __name__ == "__main__":
    sys.exit(main())
