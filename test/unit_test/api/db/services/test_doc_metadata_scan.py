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
"""Loader-level regression for the OpenSearch metadata scroll scan.

Issue #21522: ``DocMetadataService.get_flatted_meta_by_kbs`` paged the metadata
index 1,000 rows at a time, so its 11th page asked for ``from=10000`` and the
OpenSearch result window rejected it. The loader now consumes one
connector-owned scroll cursor when the backend provides ``scan``; the cursor
does not sort, so legacy rows whose ``_source`` has no ``id`` (before #15473
moved the identifier into ``_id``) are read like any other row instead of
being skipped at a batch boundary.

The service module is loaded by path with the app stack stubbed, so this test
does not need a database driver or a live OpenSearch.
"""

import importlib.util
import sys
import types
from pathlib import Path
from types import SimpleNamespace

import pytest

_REPO_ROOT = Path(__file__).resolve().parents[5]
_SERVICE_PATH = _REPO_ROOT / "api" / "db" / "services" / "doc_metadata_service.py"


class _OrderByExpr:
    def __init__(self):
        self.fields = []

    def asc(self, field):
        self.fields.append((field, 0))
        return self


class _ScrollConn:
    """Minimal connector exposing what the metadata loader needs."""

    def __init__(self, pages, fail_after_pages=None):
        self._pages = list(pages)
        self._fail_after_pages = fail_after_pages
        self.scan_calls = 0
        self.pages_yielded = 0
        self.last_call = None

    def scan(self, condition, index_names, knowledgebase_ids):
        self.scan_calls += 1
        self.last_call = (dict(condition), index_names, list(knowledgebase_ids))
        for page in self._pages:
            if self._fail_after_pages is not None and self.pages_yielded >= self._fail_after_pages:
                raise RuntimeError("OpenSearch partial results: 1 shard(s) failed.")
            self.pages_yielded += 1
            yield page


def _pages(total=12000, batch=1000):
    """Rows split so every second row has no ``id`` in ``_source``."""
    pages = []
    for start in range(0, total, batch):
        page = []
        for i in range(start, min(start + batch, total)):
            doc_id = f"doc-{i:06d}"
            source = {"meta_fields": {"tag": [doc_id]}}
            if i % 2 == 0:
                source["id"] = doc_id
            page.append({"_id": doc_id, "_source": source})
        pages.append(page)
    return pages


def _install_stubs():
    saved = {}
    for name in ("api.db.db_models", "common.settings", "common.doc_store.doc_store_base", "common.metadata_utils"):
        saved[name] = sys.modules.get(name)

    class _FakeDB:
        def connection_context(self):
            def decorator(fn):
                return fn

            return decorator

    db_models = types.ModuleType("api.db.db_models")
    db_models.DB = _FakeDB()
    db_models.Document = SimpleNamespace()
    db_models.Knowledgebase = SimpleNamespace()
    sys.modules["api.db.db_models"] = db_models

    settings = types.ModuleType("common.settings")
    settings.docStoreConn = None
    settings.DOC_ENGINE_INFINITY = False
    settings.DOC_ENGINE_OCEANBASE = False
    settings.DOC_ENGINE = "opensearch"
    sys.modules["common.settings"] = settings

    doc_store_base = types.ModuleType("common.doc_store.doc_store_base")
    doc_store_base.OrderByExpr = _OrderByExpr
    sys.modules["common.doc_store.doc_store_base"] = doc_store_base

    metadata_utils = types.ModuleType("common.metadata_utils")
    metadata_utils.dedupe_list = lambda values: values
    sys.modules["common.metadata_utils"] = metadata_utils
    return saved


def _restore_modules(saved):
    for name, module in saved.items():
        if module is None:
            sys.modules.pop(name, None)
        else:
            sys.modules[name] = module


@pytest.fixture(scope="module")
def service():
    saved = _install_stubs()
    spec = importlib.util.spec_from_file_location("_doc_metadata_service_under_test", _SERVICE_PATH)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    yield module
    _restore_modules(saved)


def _prepare(monkeypatch, service, conn):
    monkeypatch.setattr(service.settings, "docStoreConn", conn, raising=False)
    monkeypatch.setattr(service.settings, "DOC_ENGINE_INFINITY", False, raising=False)
    monkeypatch.setattr(service.Knowledgebase, "get_by_id", staticmethod(lambda kb_id: SimpleNamespace(tenant_id="t")), raising=False)
    monkeypatch.setattr(service.DocMetadataService, "_get_doc_meta_index_name", staticmethod(lambda tenant_id: "meta_idx"), raising=False)


def test_loader_reads_every_row_once_through_one_scan(monkeypatch, service):
    conn = _ScrollConn(_pages())
    _prepare(monkeypatch, service, conn)

    meta = service.DocMetadataService.get_flatted_meta_by_kbs(["kb-1"])

    assert conn.scan_calls == 1, "the loader must consume one cursor, not one per page"
    assert conn.pages_yielded == 12
    assert conn.last_call == ({"kb_id": ["kb-1"]}, "meta_idx", ["kb-1"])
    assert len(meta["tag"]) == 12000, "a row was skipped or duplicated"
    assert all(len(doc_ids) == 1 for doc_ids in meta["tag"].values())
    assert sum(len(doc_ids) for doc_ids in meta["tag"].values()) == 12000


def test_loader_does_not_return_a_partial_scan(monkeypatch, service):
    conn = _ScrollConn(_pages(), fail_after_pages=3)
    _prepare(monkeypatch, service, conn)

    meta = service.DocMetadataService.get_flatted_meta_by_kbs(["kb-1"])

    assert conn.pages_yielded == 3
    assert meta == {}, "a failed scan must not be returned as a complete one"
