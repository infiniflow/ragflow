#
#  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
#
#  Licensed under the Apache License, Version 2.0 (the "License");
#  you may not use this file except in compliance with the License.
#  You may obtain a copy of the License at
#
#      http://www.apache.org/licenses/LICENSE-2.0
#
#  Unless required by applicable law or agreed to in writing, software
#  distributed under the License is distributed on an "AS IS" BASIS,
#  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
#  See the License for the specific language governing permissions and
#  limitations under the License.
#
"""Deep pagination past ``index.max_result_window`` on the OpenSearch backend.

Issue #21522: retrieval with a metadata condition over a dataset holding more
than 10,000 documents fails with

    RequestError(400, 'search_phase_execution_exception',
    'Result window is too large, from + size must be less than or equal to:
     [10000] but was [11000] ...')

``DocMetadataService.get_flatted_meta_by_kbs`` pages the doc-metadata index
1,000 rows at a time, so its 11th request asks for ``from=10000, size=1000``.
``ESConnection.search`` stops emitting ``from`` once ``offset + limit`` exceeds
``MAX_RESULT_WINDOW`` and walks the result set with ``search_after`` instead
(``_search_with_search_after``, resolving a sortable ``id`` field through the
index mapping). The OpenSearch connector applied the page unconditionally, so
the same caller that passes on Elasticsearch raises on OpenSearch.

These tests drive ``OSConnection.search`` against a fake client that enforces
the same window rejection as a real cluster, so the regression is observable
without a live OpenSearch.
"""

from __future__ import annotations

import copy
import sys
import types
from unittest.mock import MagicMock

import pytest

opensearchpy = pytest.importorskip("opensearchpy")

pytestmark = pytest.mark.p2

_WINDOW = 10000
_TOTAL_DOCS = 20000

_KEYWORD_ID = {"full_name": "id", "mapping": {"id": {"type": "keyword"}}}
_TEXT_ID = {
    "full_name": "id",
    "mapping": {"id": {"type": "text", "fields": {"keyword": {"type": "keyword", "ignore_above": 256}}}},
}
_UNSORTABLE_ID = {"full_name": "id", "mapping": {"id": {"type": "text"}}}


def _install_module(name: str, **attrs) -> types.ModuleType:
    mod = sys.modules.get(name)
    if mod is None:
        mod = types.ModuleType(name)
        sys.modules[name] = mod
    for key, value in attrs.items():
        if not hasattr(mod, key):
            setattr(mod, key, value)
    return mod


def _install_module_stubs() -> None:
    """Keep ``opensearch_conn`` importable without the full storage stack."""
    _install_module(
        "common.settings",
        OS={"hosts": "stub", "username": "u", "password": "p"},
        ES={},
        DOC_ENGINE_INFINITY=False,
        DOC_ENGINE_OCEANBASE=False,
        DOC_ENGINE="opensearch",
        docStoreConn=None,
    )
    _install_module(
        "rag.nlp",
        is_english=lambda *_args, **_kwargs: False,
        rag_tokenizer=MagicMock(),
    )


def _resolve_os_connection_class():
    """``OSConnection`` is wrapped by ``@singleton``; recover the real class."""
    from rag.utils import opensearch_conn

    candidate = opensearch_conn.OSConnection
    if isinstance(candidate, type):
        return candidate
    for cell in getattr(candidate, "__closure__", None) or ():
        contents = cell.cell_contents
        if isinstance(contents, type):
            return contents
    raise RuntimeError("Could not locate the OSConnection class in module scope")


def _connection(field_mappings: dict):
    cls = _resolve_os_connection_class()
    conn = cls.__new__(cls)
    conn.os = MagicMock()
    conn.os.indices.get_field_mapping.return_value = field_mappings
    conn.info = {"version": {"number": "2.18.0"}}
    conn.hybrid_search_enabled = False
    return conn


def _install_module_stubs() -> None:
    """Keep ``opensearch_conn`` importable without the full storage stack."""
    _install_module(
        "common.settings",
        OS={"hosts": "stub", "username": "u", "password": "p"},
        ES={},
        DOC_ENGINE_INFINITY=False,
        DOC_ENGINE_OCEANBASE=False,
        DOC_ENGINE="opensearch",
        docStoreConn=None,
    )
    _install_module(
        "rag.nlp",
        is_english=lambda *_args, **_kwargs: False,
        rag_tokenizer=MagicMock(),
    )


@pytest.fixture(scope="module", autouse=True)
def _stubbed_imports():
    """Install the import stubs for this module only, then restore.

    ``opensearch_conn`` needs ``common.settings`` and ``rag.nlp`` at import
    time, but ``rag.nlp`` is a real package: leaving a ``types.ModuleType``
    stand-in in ``sys.modules`` would make a later ``import rag.nlp.delim`` in
    the same session fail with "'rag.nlp' is not a package". Install the stubs
    here and put the previous entries back when the module finishes, so
    collecting this file cannot affect collection of another one.
    """
    saved = {name: sys.modules.get(name) for name in ("common.settings", "rag.nlp")}
    _install_module_stubs()
    yield
    for name, module in saved.items():
        if module is None:
            sys.modules.pop(name, None)
        else:
            sys.modules[name] = module


_TOTAL_DOCS = 20000
_BATCH = 1000


class _FakeScroll:
    """Serve ``total`` hits through scroll pages, with optional failures."""

    def __init__(self, total=_TOTAL_DOCS, source_id=True, timeout_page=None, failed_shard_page=None):
        self.total = total
        self.source_id = source_id
        self.timeout_page = timeout_page
        self.failed_shard_page = failed_shard_page
        self.pages_served = 0
        self.search_calls = 0
        self.scroll_calls = 0
        self.clear_calls = []
        self.batch_sizes = []
        self.last_query = None

    def _hits(self, offset, size):
        out = []
        for i in range(offset, min(offset + size, self.total)):
            hit = {"_id": f"doc-{i:06d}"}
            hit["_source"] = {"id": f"doc-{i:06d}"} if self.source_id else {"meta_fields": {}}
            out.append(hit)
        return out

    def _response(self, offset, size):
        self.pages_served += 1
        page = self.pages_served
        res = {
            "_scroll_id": "scroll-1",
            "_shards": {"total": 1, "successful": 1, "failed": 0},
            "timed_out": False,
            "hits": {"hits": self._hits(offset, size)},
        }
        if page == self.timeout_page:
            res["timed_out"] = True
        if page == self.failed_shard_page:
            res["_shards"] = {"total": 2, "successful": 1, "failed": 1}
        return res

    def search(self, index=None, body=None, **_kwargs):
        self.search_calls += 1
        self.last_query = copy.deepcopy(body)
        size = int((body or {}).get("size", 0))
        self.batch_sizes.append(size)
        return self._response(0, size)

    def scroll(self, scroll_id=None, scroll=None, **_kwargs):
        self.scroll_calls += 1
        size = self.batch_sizes[-1] if self.batch_sizes else 0
        return self._response(self.pages_served * size, size)

    def clear_scroll(self, scroll_id=None, **_kwargs):
        self.clear_calls.append(scroll_id)
        return {"succeeded": True}


def _scan(conn):
    return list(conn.scan(condition={"kb_id": ["kb-1"]}, index_names="meta_idx", knowledgebase_ids=["kb-1"]))


def test_scan_reads_every_row_once_across_pages():
    """20,000 rows are read through one cursor, one batch per request."""
    conn = _connection({})
    fake = _FakeScroll()
    conn.os = fake

    batches = _scan(conn)

    ids = [hit["_id"] for batch in batches for hit in batch]
    assert len(ids) == _TOTAL_DOCS
    assert len(set(ids)) == _TOTAL_DOCS, "a row was returned twice or skipped"
    assert fake.search_calls == 1, "the scan must not restart per page"
    assert fake.scroll_calls == _TOTAL_DOCS // _BATCH, "each follow-up page needs one scroll call"
    assert fake.clear_calls == ["scroll-1"], "the cursor must be cleared at the end"
    assert fake.batch_sizes == [_BATCH]


def test_scan_returns_rows_without_a_source_id():
    """Legacy rows keyed only by ``_id`` are ordinary rows to a scroll."""
    conn = _connection({})
    fake = _FakeScroll(source_id=False)
    conn.os = fake

    batches = _scan(conn)

    ids = [hit["_id"] for batch in batches for hit in batch]
    assert len(ids) == _TOTAL_DOCS
    assert len(set(ids)) == _TOTAL_DOCS


def test_scan_query_keeps_the_kb_filter():
    """The scan must apply the same structural filter as a page search."""
    conn = _connection({})
    fake = _FakeScroll(total=10)
    conn.os = fake

    _scan(conn)

    filters = fake.last_query["query"]["bool"]["filter"]
    assert {"terms": {"kb_id": ["kb-1"]}} in filters


def test_scan_rejects_a_timed_out_later_batch():
    """A timed-out batch must fail the scan, not be returned as complete."""
    conn = _connection({})
    fake = _FakeScroll(timeout_page=3)
    conn.os = fake

    with pytest.raises(Exception) as excinfo:
        _scan(conn)
    assert "timeout" in str(excinfo.value).lower()
    assert fake.clear_calls == ["scroll-1"], "a failed scan must still clear the cursor"


def test_scan_rejects_a_batch_with_failed_shards():
    """Partial shard results must not advance the scan."""
    conn = _connection({})
    fake = _FakeScroll(failed_shard_page=2)
    conn.os = fake

    with pytest.raises(Exception) as excinfo:
        _scan(conn)
    assert "partial" in str(excinfo.value).lower()
    assert fake.clear_calls == ["scroll-1"]


_KEYWORD_ID = {"full_name": "id", "mapping": {"id": {"type": "keyword"}}}
_TEXT_ID = {"full_name": "id", "mapping": {"id": {"type": "text", "fields": {"keyword": {"type": "keyword"}}}}}
_UNSORTABLE_ID = {"full_name": "id", "mapping": {"id": {"type": "text"}}}


def _conn_with_search(field_mapping):
    conn = _connection({"ragflow_kb": {"mappings": {"id": field_mapping}}})
    captured = {"body": None}

    def search(index=None, body=None, **_kwargs):
        captured["body"] = body
        return {"timed_out": False, "hits": {"hits": [{"_id": "1", "_source": {"id": "1"}}]}}

    conn.os.search.side_effect = search
    return conn, captured


def _search_page(conn):
    from common.doc_store.doc_store_base import OrderByExpr

    return conn.search(["*"], [], {}, [], OrderByExpr().asc("id"), 0, 10, "ragflow_kb", ["kb-1"])


@pytest.mark.parametrize("mapping, expected_field", [(_KEYWORD_ID, "id"), (_TEXT_ID, "id.keyword")])
def test_search_sorts_on_the_sortable_id_form(mapping, expected_field):
    """``order_by.asc("id")`` must resolve the sortable form from the mapping."""
    conn, captured = _conn_with_search(mapping)

    _search_page(conn)

    sorts = captured["body"]["sort"]
    assert sorts[0][expected_field]["order"] == "asc"
    assert conn.os.indices.get_field_mapping.call_args.kwargs["fields"] == "id"


def test_search_drops_an_unsortable_id_sort():
    """A text-only ``id`` cannot be sorted on; the id sort is dropped."""
    conn, captured = _conn_with_search(_UNSORTABLE_ID)

    _search_page(conn)

    assert "sort" not in captured["body"] or captured["body"]["sort"] == []


def test_search_falls_back_to_a_plain_id_sort_when_the_mapping_lookup_fails():
    """A mapping-read failure keeps the plain ``id`` sort instead of erroring."""
    conn, captured = _conn_with_search(_KEYWORD_ID)
    conn.os.indices.get_field_mapping.side_effect = Exception("denied")

    _search_page(conn)

    sorts = captured["body"]["sort"]
    assert sorts[0]["id"]["order"] == "asc"
