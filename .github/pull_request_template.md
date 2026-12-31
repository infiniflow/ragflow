### Summary

<!-- One or two sentences: what breaks, where, and what this PR makes happen instead. Link the issue. -->

### Current state

<!--
What happens on the target branch today. A reviewer should be able to reproduce it from this text alone.
For `fix` PRs, explain why the defect occurs, not only its symptoms or triggering conditions: identify the
underlying cause and cite the supporting evidence (failing test, trace or log line, debugger output,
`file:line`, or the introducing commit).
-->

- Entry point: `...` (handler / CLI command / UI page), reached by `...`
- Observed now: `...`
- Expected instead: `...`
- Traced on `<target-branch>` at `<sha>` (`file:line`). This PR is based on `<sha>`.

### What this PR changes

<!--
The smallest complete change. For `fix` PRs, describe the fix for the underlying cause identified in
Current state, not only a guard against the symptom. Name the callers, config, migrations and tests it
had to reach, plus any user-visible trade-off.
-->

- `...`
- Behavior change for existing deployments: none | `...`
- Out of scope: `...` (a separate PR, not stacked on this one)

### Evidence this PR achieves its goal

<!--
Reviewers should be able to verify the change without running it. For each result, give the command
and revision tested (the base commit or a local revert for the failure, the PR head for the fix).
For `fix` PRs, show evidence that confirms the root cause stated in Current state, not only the changed
symptom. For changes with multiple user scenarios, group evidence by scenario. Show concrete inputs,
observed results and relevant edge cases. Keep the detail proportional to the change.
-->

**Before the change (failure reproduced)**
```
$ <command>
<output showing the current wrong behavior>
```

**After the change**
```
$ <command>
<output showing the intended behavior>
```

**Regression test**: `Test...` in `path/file_test.go`; state how you confirmed it fails without the change and passes with it.

**UI changes** — Capture before and after screenshots or a short recording in a real browser.
Show comparable states side by side when useful. Identify fixtures and mocked services.
Exclude real accounts, keys and user data. Explain any state you could not capture.

**Not verified**: what you did not run and why (no Go toolchain, no Infinity instance, needs a real LLM or GPU, …). Delete this line only when everything above was executed.

### Checklist

- [ ] I described the current behavior, not only my change
- [ ] Every result in Evidence has the command and the state it ran on
- [ ] I ran the narrowest tests for the touched packages (`bash build.sh --test ./path/...`, or the matching `npm run lint` / `type-check` / `test` for `web/`)
- [ ] This PR is not stacked on another PR
- [ ] I updated the docs, or the database change log, where this change requires it
