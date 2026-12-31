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
import json
from collections.abc import Iterator
from typing import Any

from .base import Base
from .document import Document


def _document_query_filters(suffix: str | list[str] | None, run: str | list[str] | None, metadata_condition: dict[str, Any] | None) -> dict[str, Any]:
    filters = {}
    for key, values in (("suffix", suffix), ("run", run)):
        if values:
            filters[key] = values.copy() if isinstance(values, list) else values
    if metadata_condition is not None:
        filters["metadata_condition"] = json.dumps(metadata_condition, ensure_ascii=False, allow_nan=False, separators=(",", ":"))
    return filters


class DataSet(Base):
    class ParserConfig(Base):
        def __init__(self, rag, res_dict):
            super().__init__(rag, res_dict)

    def __init__(self, rag, res_dict):
        self.id = ""
        self.name = ""
        self.avatar = ""
        self.tenant_id = None
        self.description = ""
        self.embedding_model = ""
        self.permission = "me"
        self.document_count = 0
        self.chunk_count = 0
        self.parser_id = ""
        self.pipeline_id = None
        self.pipeline_version_id = None
        self.pipeline_version_outdated = False
        self.language = None
        self.parser_config = None
        self.pagerank = 0
        for k in list(res_dict.keys()):
            if k not in self.__dict__:
                res_dict.pop(k)
        super().__init__(rag, res_dict)

    def _update_from_dict(self, rag, res_dict):
        super()._update_from_dict(rag, res_dict)
        # Base wraps nested dicts in a plain Base, which create_dataset() rejects.
        if isinstance(res_dict.get("parser_config"), dict):
            self.parser_config = self.ParserConfig(rag, res_dict["parser_config"])

    @property
    def parse_type(self) -> int:
        """1 when parsed by a builtin parser, 2 when parsed by an ingestion pipeline."""
        return 2 if self.pipeline_id else 1

    def update(self, update_message: dict):
        if "chunk_method" in update_message:
            raise ValueError("chunk_method is not supported by RAGFlow 1.0; use parse_type with parser_id or pipeline_id")
        res = self.put(f"/datasets/{self.id}", update_message)
        res = res.json()
        if res.get("code") != 0:
            raise Exception(res["message"])

        data = res.get("data")
        if data is None:
            return self
        # BuiltIn datasets omit pipeline_id from the response; clear the previous
        # mode before merging so a Pipeline -> BuiltIn update cannot leave stale state.
        self.pipeline_id = data.get("pipeline_id") or None
        self.pipeline_version_id = None
        self.pipeline_version_outdated = False
        self._update_from_dict(self.rag, data)
        return self

    def upload_documents(self, document_list: list[dict]):
        url = f"/datasets/{self.id}/documents"
        files = [("file", (ele["display_name"], ele["blob"])) for ele in document_list]
        res = self.post(path=url, json=None, files=files)
        res = res.json()
        if res.get("code") == 0:
            doc_list = []
            for doc in res.get("data") or []:
                document = Document(self.rag, doc)
                doc_list.append(document)
            return doc_list
        raise Exception(res.get("message"))

    def list_documents(
        self,
        id: str | None = None,
        ids: list[str] | None = None,
        name: str | None = None,
        keywords: str | None = None,
        page: int = 1,
        page_size: int = 30,
        orderby: str = "create_time",
        desc: bool = True,
        create_time_from: int = 0,
        create_time_to: int = 0,
        *,
        suffix: str | list[str] | None = None,
        run: str | list[str] | None = None,
        metadata_condition: dict[str, Any] | None = None,
    ):
        data = self._document_page(
            id=id,
            ids=ids,
            name=name,
            keywords=keywords,
            page=page,
            page_size=page_size,
            orderby=orderby,
            desc=desc,
            create_time_from=create_time_from,
            create_time_to=create_time_to,
            **_document_query_filters(suffix, run, metadata_condition),
        )
        return [Document(self.rag, row) for row in data["docs"]]

    def iter_documents(
        self,
        *,
        id: str | None = None,
        ids: list[str] | None = None,
        name: str | None = None,
        keywords: str | None = None,
        page_size: int = 30,
        orderby: str = "create_time",
        desc: bool = True,
        create_time_from: int = 0,
        create_time_to: int = 0,
        suffix: str | list[str] | None = None,
        run: str | list[str] | None = None,
        metadata_condition: dict[str, Any] | None = None,
    ) -> Iterator[Document]:
        """Yield matching document rows in server order, fetching one page at a time."""
        # Capture the selection before returning the lazy iterator.
        return self._iter_document_rows(
            id=id,
            ids=ids.copy() if ids is not None else None,
            name=name,
            keywords=keywords,
            page_size=page_size,
            orderby=orderby,
            desc=desc,
            create_time_from=create_time_from,
            create_time_to=create_time_to,
            **_document_query_filters(suffix, run, metadata_condition),
        )

    def _iter_document_rows(self, *, page_size: int, **filters: Any) -> Iterator[Document]:
        page = 1
        known_total: int | None = None
        while True:
            data = self._document_page(page=page, page_size=page_size, **filters)
            docs = data["docs"]
            for row in docs:
                yield Document(self.rag, row)
            raw_total = data.get("total")
            if isinstance(raw_total, int) and not isinstance(raw_total, bool):
                known_total = raw_total
            # Creation time filters apply after pagination. Even an empty page may have a successor.
            if known_total is not None:
                if page * page_size >= known_total:
                    return
            elif len(docs) < page_size:
                return
            page += 1

    def _document_page(self, *, ids: list[str] | None, **params: Any) -> dict[str, Any]:
        if params["id"] and ids:
            raise ValueError("Cannot use both 'id' and 'ids' parameters at the same time.")
        if ids:
            params["ids"] = ids
        res = self.get(f"/datasets/{self.id}/documents", params=params).json()
        if res.get("code") != 0:
            raise Exception(res["message"])
        data = res.get("data") or {}
        return {**data, "docs": data.get("docs") or [], "total": data.get("total")}

    def delete_documents(self, ids: list[str] | None = None, delete_all: bool = False):
        res = self.rm(f"/datasets/{self.id}/documents", {"ids": ids, "delete_all": delete_all})
        res = res.json()
        if res.get("code") != 0:
            raise Exception(res["message"])

    def _get_documents_status(self, document_ids):
        import time

        terminal_states = {"DONE", "FAIL", "CANCEL"}
        ingestion_terminal_states = {"COMPLETED": "DONE", "FAILED": "FAIL", "STOPPED": "CANCEL"}
        interval_sec = 1
        pending = set(document_ids)
        finished = []
        while pending:
            for doc_id in list(pending):
                docs = self.list_documents(id=doc_id)
                if not docs:
                    raise RuntimeError(f"Document {doc_id} not found while waiting for parsing to finish")
                doc = docs[0]
                status = ingestion_terminal_states.get(doc.ingestion_status)
                if status:
                    finished.append((doc_id, status, doc.chunk_count, doc.token_count))
                    pending.discard(doc_id)
                elif isinstance(doc.run, str) and doc.run.upper() in terminal_states:
                    finished.append((doc_id, doc.run, doc.chunk_count, doc.token_count))
                    pending.discard(doc_id)
                elif float(doc.progress or 0.0) >= 1.0:
                    finished.append((doc_id, "DONE", doc.chunk_count, doc.token_count))
                    pending.discard(doc_id)
            if pending:
                time.sleep(interval_sec)
        return finished

    def async_parse_documents(self, document_ids):
        res = self.post(f"/datasets/{self.id}/chunks", {"document_ids": document_ids})
        res = res.json()
        if res.get("code") != 0:
            raise Exception(res.get("message"))

    def parse_documents(self, document_ids):
        try:
            self.async_parse_documents(document_ids)
            return self._get_documents_status(document_ids)
        except KeyboardInterrupt:
            self._cancel_unfinished_documents(document_ids)

        return self._get_documents_status(document_ids)

    def _cancel_unfinished_documents(self, document_ids):
        # A stop request fails at the first document that has already finished and
        # leaves the others parsing, so send one request per document.
        error = None
        for doc_id in dict.fromkeys(document_ids):
            try:
                self.async_cancel_parse_documents([doc_id])
            except Exception as e:  # noqa: BLE001 - SDK raises plain Exception; re-raised below.
                try:
                    docs = self.list_documents(id=doc_id)
                except Exception:  # noqa: BLE001 - keep the stop error and go on with the next document.
                    docs = []
                if not docs or docs[0].ingestion_status not in {"COMPLETED", "FAILED"}:
                    error = error or e
        if error:
            raise error

    def async_cancel_parse_documents(self, document_ids):
        res = self.rm(f"/datasets/{self.id}/chunks", {"document_ids": document_ids})
        res = res.json()
        if res.get("code") != 0:
            raise Exception(res.get("message"))

    def get_auto_metadata(self) -> dict[str, Any]:
        """
        Retrieve auto-metadata configuration for a dataset via SDK.
        """
        res = self.get(f"/datasets/{self.id}/metadata/config")
        res = res.json()
        if res.get("code") == 0:
            return res["data"]
        raise Exception(res["message"])

    def update_auto_metadata(self, **config: Any) -> dict[str, Any]:
        """
        Update auto-metadata configuration for a dataset via SDK.
        """
        res = self.put(f"/datasets/{self.id}/metadata/config", config)
        res = res.json()
        if res.get("code") == 0:
            return res["data"]
        raise Exception(res["message"])
