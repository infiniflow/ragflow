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
from types import SimpleNamespace
from unittest.mock import MagicMock, patch

from ragflow_sdk.modules.dataset import DataSet


def make_dataset(snapshots):
    dataset = DataSet(MagicMock(), {"id": "dataset-1"})
    remaining = iter(snapshots)
    dataset.list_documents = lambda id=None: [next(remaining)]
    return dataset


def document(ingestion_status, chunk_count=0, token_count=0):
    return SimpleNamespace(
        ingestion_status=ingestion_status,
        run="RUNNING",
        progress=1.0,
        chunk_count=chunk_count,
        token_count=token_count,
    )


def test_running_ingestion_at_full_progress_keeps_polling():
    dataset = make_dataset([document("RUNNING"), document("COMPLETED", 3, 42)])
    with patch("time.sleep"):
        assert dataset._get_documents_status(["doc-1"]) == [("doc-1", "DONE", 3, 42)]


def test_scheduled_ingestion_at_full_progress_keeps_polling():
    dataset = make_dataset([document("SCHEDULED"), document("COMPLETED", 2, 20)])
    with patch("time.sleep"):
        assert dataset._get_documents_status(["doc-1"]) == [("doc-1", "DONE", 2, 20)]


def test_full_progress_without_ingestion_status_is_done():
    dataset = make_dataset([document(None, 1, 10)])
    with patch("time.sleep") as sleep:
        assert dataset._get_documents_status(["doc-1"]) == [("doc-1", "DONE", 1, 10)]
    sleep.assert_not_called()
