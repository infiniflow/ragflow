### Summary

<!-- One or two sentences: what breaks, where, and what this PR makes happen instead. Link the issue. -->

### Current state

<!-- What happens on the target branch today. A reviewer should be able to reproduce it from this text alone. -->

- Entry point: `...` (handler / CLI command / UI page), reached by `...`
- Observed now: `...`
- Expected instead: `...`
- Traced on `main` at `<sha>` (`file:line`); this PR is based on `<sha>`

### What this PR changes

<!-- The smallest complete change. Name the callers, config, migrations and tests it had to reach, plus any user-visible trade-off. -->

- `...`
- Behavior change for existing deployments: none | `...`
- Out of scope: `...` (a separate PR, not stacked on this one)

### Evidence this PR achieves its goal

<!-- Reviewers verify statically and do not run your change. The proof has to be here: the command for each result, the failure recorded before the change, and the result on this PR's head. -->

**Before the change (failure reproduced)**
```
$ <command, on the base commit or on the change reverted locally>
<output showing the current wrong behavior>
```

**After the change**
```
$ <command>
<output showing the intended behavior>
```

**Regression test**: `Test...` in `path/file_test.go`; state how you confirmed it fails without the change and passes with it.

**UI changes**: before/after screenshots or a short recording, with no real accounts, keys or user data. If a state cannot be captured, say which one is missing.

**Not verified**: what you did not run and why (no Go toolchain, no Infinity instance, needs a real LLM or GPU, …). Delete this line only when everything above was executed.

### Checklist

- [ ] I described the current behavior, not only my change
- [ ] The before-change output names the base commit or the reverted state it came from, and the after-change output and the regression test come from this PR's head
- [ ] I ran the narrowest tests for the touched packages (`bash build.sh --test ./path/...`, or the matching `npm run lint` / `type-check` / `test` for `web/`)
- [ ] This PR is not stacked on another PR
- [ ] I updated the docs, or the database change log, where this change requires it
