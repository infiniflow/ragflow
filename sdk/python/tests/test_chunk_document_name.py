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
from unittest.mock import MagicMock

from ragflow_sdk.modules.chunk import Chunk


def make_chunk(payload):
    return Chunk(MagicMock(), {"id": "chunk-1", **payload})


def test_docnm_kwd_string_populates_document_name():
    chunk = make_chunk({"docnm_kwd": "report.pdf"})
    assert chunk.document_name == "report.pdf"
    assert chunk.docnm_kwd == "report.pdf"


def test_docnm_kwd_list_populates_document_name():
    chunk = make_chunk({"docnm_kwd": ["report.pdf"]})
    assert chunk.document_name == "report.pdf"


def test_document_name_takes_precedence_over_docnm_kwd():
    chunk = make_chunk({"document_name": "explicit.pdf", "document_keyword": "keyword.pdf", "docnm_kwd": "docnm.pdf"})
    assert chunk.document_name == "explicit.pdf"


def test_document_keyword_takes_precedence_over_docnm_kwd():
    chunk = make_chunk({"document_keyword": "keyword.pdf", "docnm_kwd": "docnm.pdf"})
    assert chunk.document_name == "keyword.pdf"


def test_missing_or_empty_docnm_kwd_keeps_empty_document_name():
    assert make_chunk({}).document_name == ""
    assert make_chunk({"docnm_kwd": []}).document_name == ""


def test_normalized_keys_populate_id_and_document_name():
    chunk = Chunk(MagicMock(), {"chunk_id": "chunk-9", "document_keyword": "normalized.pdf"})
    assert chunk.id == "chunk-9"
    assert chunk.chunk_id == "chunk-9"
    assert chunk.document_name == "normalized.pdf"


def test_raw_id_takes_precedence_over_chunk_id():
    chunk = Chunk(MagicMock(), {"id": "raw-1", "chunk_id": "normalized-1", "docnm_kwd": "report.pdf"})
    assert chunk.id == "raw-1"
    assert chunk.document_name == "report.pdf"


def test_empty_document_name_does_not_fail_batch():
    chunks = [make_chunk({"document_name": ""}), make_chunk({"docnm_kwd": "report.pdf"})]
    assert [chunk.document_name for chunk in chunks] == ["", "report.pdf"]
