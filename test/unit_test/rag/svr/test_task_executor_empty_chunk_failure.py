"""Regression tests for infiniflow/ragflow#18013 (rework of closed PR #18263).

A parser that signals failure via ``progress_callback(-1, ...)`` during
``build_chunks`` and then returns zero chunks must not be overwritten to
``progress = 1.0`` ("DONE") by the empty-chunk branch in ``do_handle_task``.

The rework avoids ``TaskService.get_task`` entirely: that method is not a
read-only getter (it mutates progress/retry_count and can abandon the task),
which was the maintainer's design objection to the original PR. Instead the
``progress_callback`` closure records a same-run failure signal locally.
"""

import ast
import textwrap
from pathlib import Path

import pytest

TASK_EXECUTOR = Path(__file__).resolve().parents[4] / "rag" / "svr" / "task_executor.py"
SOURCE = TASK_EXECUTOR.read_text()
TREE = ast.parse(SOURCE)


def _do_handle_task() -> ast.AsyncFunctionDef:
    for node in ast.walk(TREE):
        if isinstance(node, ast.AsyncFunctionDef) and node.name == "do_handle_task":
            return node
    raise AssertionError("do_handle_task not found in task_executor.py")


def _empty_chunk_if(func: ast.AsyncFunctionDef) -> ast.If:
    """Find the ``if not chunks:`` guard in do_handle_task."""
    for node in ast.walk(func):
        if isinstance(node, ast.If) and isinstance(node.test, ast.UnaryOp):
            if isinstance(node.test.operand, ast.Name) and node.test.operand.id == "chunks":
                return node
    raise AssertionError("empty-chunk branch not found")


def test_no_get_task_call_in_do_handle_task():
    """The maintainer-blocked pattern must not come back: no get_task()."""
    for node in ast.walk(_do_handle_task()):
        if isinstance(node, ast.Call):
            f = node.func
            if isinstance(f, ast.Attribute) and f.attr == "get_task":
                raise AssertionError("do_handle_task calls TaskService.get_task (has write side effects)")


def test_callback_wrapper_records_failure_signal():
    """A local wrapper around set_progress must record prog < 0."""
    func = _do_handle_task()
    wrappers = [n for n in func.body if isinstance(n, ast.FunctionDef) and n.name == "progress_callback"]
    assert wrappers, "progress_callback wrapper not defined in do_handle_task"
    src = ast.get_source_segment(SOURCE, wrappers[0])
    assert "prog is not None and prog < 0" in src, "wrapper does not detect prog < 0"
    assert 'run_state["failure_signaled"] = True' in src, "wrapper does not record the failure"
    assert "_set_progress(prog=prog, msg=msg)" in src, "wrapper must forward to set_progress"


def test_empty_chunk_branch_guards_on_failure_signal():
    """The branch must only write the message when a failure was signaled."""
    branch = _empty_chunk_if(_do_handle_task())
    inner = branch.body[0]
    assert isinstance(inner, ast.If), "inner failure-guard If not found"
    inner_src = ast.get_source_segment(SOURCE, inner)
    assert 'run_state["failure_signaled"]' in inner_src, "branch does not check the failure signal"
    then_src = ast.get_source_segment(SOURCE, inner.body[0])
    assert "progress_callback(msg=" in then_src, "failure path must be message-only"
    assert "1.0" not in then_src, "failure path must not write progress=1.0"
    else_src = ast.get_source_segment(SOURCE, inner.orelse[0])
    assert "progress_callback(1.0" in else_src, "genuinely-empty path must still complete at 1.0"


def _extract_runtime_harness() -> str:
    """Build an executable harness from the REAL wrapper and branch source."""
    wrapper = next(n for n in _do_handle_task().body if isinstance(n, ast.FunctionDef) and n.name == "progress_callback")
    wrapper_src = textwrap.dedent(ast.get_source_segment(SOURCE, wrapper))
    branch_src = textwrap.dedent(ast.get_source_segment(SOURCE, _empty_chunk_if(_do_handle_task())))
    branch_src = textwrap.indent(branch_src, "    ").rstrip()
    assert branch_src.endswith("return"), "extracted branch should end in return"
    branch_src = branch_src[: -len("return")] + "return calls"
    return (
        "def simulate(fail_first):\n"
        "    calls = []\n"
        "\n"
        '    def _set_progress(prog=None, msg="Processing..."):\n'
        "        calls.append(prog)\n"
        "\n"
        '    run_state = {"failure_signaled": False}\n'
        "\n" + textwrap.indent(wrapper_src, "    ") + "\n\n"
        "    if fail_first:\n"
        '        progress_callback(-1, msg="parser exploded")\n'
        "\n"
        "    chunks = []\n"
        '    task_document_name = "doc.pdf"\n' + branch_src + "\n"
    )


def _run_simulation(fail_first: bool):
    namespace = {}
    exec(_extract_runtime_harness(), namespace)
    return namespace["simulate"](fail_first)


def test_runtime_failed_parser_keeps_failure_state():
    """Parser signaled -1, then zero chunks: no progress=1.0 may be written."""
    first = _run_simulation(True)
    second = _run_simulation(True)
    assert first == second, "simulation is not deterministic"
    assert 1.0 not in first, f"progress=1.0 written over a failure: {first}"
    assert first == [-1, None], f"expected [-1, msg-only], got {first}"


def test_runtime_genuinely_empty_document_completes():
    """No failure signal, zero chunks: terminal progress=1.0 is written."""
    first = _run_simulation(False)
    second = _run_simulation(False)
    assert first == second, "simulation is not deterministic"
    assert first == [1.0], f"expected [1.0], got {first}"


# ---------------------------------------------------------------------------
# The default Python worker (TE_RUN_MODE=0) runs TaskManager.run_refactored_task
# -> TaskHandler, not do_handle_task. The same guarantee has to hold there: a
# parser that reported -1 and produced no chunks must not be completed at 1.0
# by the refactored handler's empty-chunk branch.
# ---------------------------------------------------------------------------

REFACTOR_DIR = Path(__file__).resolve().parents[4] / "rag" / "svr" / "task_executor_refactor"
CONTEXT_SOURCE = (REFACTOR_DIR / "task_context.py").read_text()
HANDLER_SOURCE = (REFACTOR_DIR / "task_handler.py").read_text()
PDF_PARSER_SOURCE = (Path(__file__).resolve().parents[4] / "deepdoc" / "parser" / "pdf_parser.py").read_text()


def _refactored_empty_chunk_if() -> ast.If:
    """Find the ``if not chunks:`` guard in TaskHandler._run_standard_chunking_impl."""
    tree = ast.parse(HANDLER_SOURCE)
    for node in ast.walk(tree):
        if isinstance(node, ast.AsyncFunctionDef) and node.name == "_run_standard_chunking_impl":
            for child in ast.walk(node):
                if isinstance(child, ast.If) and isinstance(child.test, ast.UnaryOp):
                    operand = child.test.operand
                    if isinstance(operand, ast.Name) and operand.id == "chunks":
                        return child
    raise AssertionError("refactored empty-chunk branch not found")


def _failure_guard(branch: ast.If) -> ast.If:
    """Find the ``if ctx.failure_signaled:`` guard inside the empty-chunk branch."""
    for node in branch.body:
        if isinstance(node, ast.If):
            segment = ast.get_source_segment(HANDLER_SOURCE, node) or ""
            if "failure_signaled" in segment:
                return node
    raise AssertionError("refactored empty-chunk branch has no failure guard")


def test_refactored_context_records_failure_signal():
    """TaskContext's bound callback must record prog < 0 and expose it."""
    tree = ast.parse(CONTEXT_SOURCE)
    init = next(
        (n for n in ast.walk(tree) if isinstance(n, ast.FunctionDef) and n.name == "__init__"),
        None,
    )
    assert init is not None
    wrappers = [n for n in init.body if isinstance(n, ast.FunctionDef) and n.name == "_progress_cb"]
    assert wrappers, "TaskContext.__init__ does not wrap the bound progress callback"
    src = ast.get_source_segment(CONTEXT_SOURCE, wrappers[0])
    assert "prog is not None and prog < 0" in src, "wrapper does not detect negative progress"
    assert "self._failure_signaled = True" in src, "wrapper does not record the failure"
    assert "bound_progress(prog=prog, msg=msg)" in src, "wrapper must forward to the bound callback"
    assert "def failure_signaled" in CONTEXT_SOURCE, "TaskContext does not expose failure_signaled"


def test_refactored_empty_chunk_branch_keeps_failure():
    """The refactored branch must not write 1.0 once a failure was signaled."""
    branch = _refactored_empty_chunk_if()
    guard = _failure_guard(branch)
    then_src = " ".join(ast.get_source_segment(HANDLER_SOURCE, n) or "" for n in guard.body)
    assert "1.0" not in then_src, "failure path must not write progress=1.0"
    assert "return" in then_src, "failure path must return before the completion write"
    after_guard = branch.body[branch.body.index(guard) + 1 :]
    assert after_guard, "no clean-empty completion path left after the guard"
    after_src = " ".join(ast.get_source_segment(HANDLER_SOURCE, n) or "" for n in after_guard)
    assert "prog=1.0" in after_src, "clean empty result must still complete at 1.0"


def _extract_refactored_harness() -> str:
    branch_src = textwrap.dedent(ast.get_source_segment(HANDLER_SOURCE, _refactored_empty_chunk_if()))
    return (
        "def timer():\n"
        "    return 0.0\n"
        "\n"
        "class Recorder:\n"
        "    def __init__(self):\n"
        "        self.records = []\n"
        "    def record(self, key, value):\n"
        "        self.records.append((key, value))\n"
        "\n"
        "class Ctx:\n"
        "    def __init__(self, calls, failure_signaled):\n"
        "        self.name = 'doc.pdf'\n"
        "        self.calls = calls\n"
        "        self.failure_signaled = failure_signaled\n"
        "        self.recording_context = Recorder()\n"
        "    def progress_cb(self, prog=None, msg='Processing...'):\n"
        "        self.calls.append(prog)\n"
        "\n"
        "class Handler:\n"
        "    async def _run_document_post_chunking_if_last(self, *args):\n"
        "        return True\n"
        "\n"
        "async def run_branch(ctx, chunks, embedding_model, vector_size, task_start_ts, self):\n" + textwrap.indent(branch_src, "    ") + "\n"
        "async def simulate(failure_signaled):\n"
        "    calls = []\n"
        "    ctx = Ctx(calls, failure_signaled)\n"
        "    await run_branch(ctx, [], None, 0, 0.0, Handler())\n"
        "    return calls, ctx.recording_context.records\n"
    )


async def _run_refactored_simulation(failure_signaled: bool):
    namespace = {}
    exec(_extract_refactored_harness(), namespace)
    return await namespace["simulate"](failure_signaled)


@pytest.mark.asyncio
async def test_refactored_failed_parser_keeps_failure_state():
    """Default worker: parser reported -1, zero chunks -> no progress=1.0."""
    first = await _run_refactored_simulation(True)
    second = await _run_refactored_simulation(True)
    assert first == second, "simulation is not deterministic"
    calls, records = first
    assert 1.0 not in calls, f"progress=1.0 written over a failure: {calls}"
    assert calls == [None], f"expected one message-only update, got {calls}"
    assert ("task_status", "failed") in records, f"task not recorded as failed: {records}"


@pytest.mark.asyncio
async def test_refactored_clean_empty_document_completes():
    """Default worker: no failure, zero chunks -> terminal progress=1.0."""
    first = await _run_refactored_simulation(False)
    second = await _run_refactored_simulation(False)
    assert first == second, "simulation is not deterministic"
    calls, records = first
    assert calls == [None, 1.0], f"expected message then 1.0, got {calls}"
    assert ("task_status", "completed") in records, f"task not recorded as completed: {records}"


def test_vision_parser_no_text_diagnostic_is_not_terminal():
    """VisionParser's empty-batch diagnostic must not carry progress=1.0."""
    tree = ast.parse(PDF_PARSER_SOURCE)
    diagnostics = []
    for node in ast.walk(tree):
        if isinstance(node, ast.Call) and node.args:
            segment = ast.get_source_segment(PDF_PARSER_SOURCE, node) or ""
            if "vision model returned no text" in segment:
                diagnostics.append(node.args[0])
    assert diagnostics, "VisionParser no-text diagnostic not found"
    for first_arg in diagnostics:
        assert not (isinstance(first_arg, ast.Constant) and first_arg.value == 1.0), "VisionParser still reports the no-text diagnostic at progress=1.0"
        assert isinstance(first_arg, ast.Constant) and first_arg.value is None, "VisionParser's no-text diagnostic should carry no progress value"
