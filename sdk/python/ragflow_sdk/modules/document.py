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

import logging

from .base import Base
from .chunk import Chunk

logger = logging.getLogger(__name__)


class _DocumentMetadata(Base):
    def __init__(self, fields):
        # Metadata is user data only. Even "rag" is a field, not the SDK client.
        self.__dict__.update(fields)

    @property
    def to_json(self):
        # Keep the exporter callable even when the field map itself contains "to_json".
        return vars(self).copy


class Document(Base):
    class ParserConfig(Base):
        def __init__(self, rag, res_dict):
            super().__init__(rag, res_dict)

    def __init__(self, rag, res_dict):
        self.id = ""
        self.name = ""
        self.thumbnail = None
        self.dataset_id = None
        self.chunk_method = "naive"
        self.pipeline_id = None
        self.pipeline_version_id = None
        self.parser_config = {"pages": [[1, 1000000]]}
        self.source_type = "local"
        self.type = ""
        self.created_by = ""
        self.size = 0
        self.token_count = 0
        self.chunk_count = 0
        self.progress = 0.0
        self.progress_msg = ""
        self.latest_ingestion_event = None
        self.process_begin_at = None
        self.process_duration = 0.0
        self.ingestion_status = ""
        self.run = "0"
        self.status = "1"
        self.meta_fields = {}
        for k in list(res_dict.keys()):
            if k not in self.__dict__:
                res_dict.pop(k)
        super().__init__(rag, res_dict)

    def _update_from_dict(self, rag, res_dict):
        fields = res_dict.get("meta_fields")
        if isinstance(fields, dict):
            res_dict = {**res_dict, "meta_fields": _DocumentMetadata(fields)}
        super()._update_from_dict(rag, res_dict)

    def update(self, update_message: dict):
        if "meta_fields" in update_message and not isinstance(update_message["meta_fields"], dict):
            raise Exception("meta_fields must be a dictionary")  # noqa: TRY002
        res = self.patch(f"/datasets/{self.dataset_id}/documents/{self.id}", update_message)
        res = res.json()
        if res.get("code") != 0:
            raise Exception(res["message"])  # noqa: TRY002

        # The server omits an empty metadata map after an explicit clear.
        if update_message.get("meta_fields") == {}:
            self.meta_fields = _DocumentMetadata({})

        # The server omits missing or unavailable events. A cached event may
        # belong to a previous run even when ingestion_status is unchanged.
        self.latest_ingestion_event = None
        data = res.get("data")
        if data:
            # The full document response omits unset pipeline IDs after a parser switch.
            self.pipeline_id = None
            self.pipeline_version_id = None
            self._update_from_dict(self.rag, data)
        return self

    def download(self):
        res = self.get(f"/datasets/{self.dataset_id}/documents/{self.id}")
        content_disposition = res.headers.get("Content-Disposition", "")
        if content_disposition.lstrip().lower().startswith("attachment"):
            logger.debug("Document.download returning attachment content dataset_id=%s document_id=%s", self.dataset_id, self.id)
            return res.content

        try:
            response = res.json()
            if isinstance(response, dict) and "code" in response and response["code"] != 0:
                raise Exception(response.get("message"))  # noqa: TRY002
        except ValueError:
            pass
        logger.debug("Document.download returning non-attachment content dataset_id=%s document_id=%s", self.dataset_id, self.id)
        return res.content

    def list_chunks(self, page=1, page_size=30, keywords="", id="", *, available: bool | None = None):
        data = {"keywords": keywords, "page": page, "page_size": page_size, "id": id}
        if available is not None:
            data["available"] = available
        res = self.get(f"/datasets/{self.dataset_id}/documents/{self.id}/chunks", data)
        res = res.json()
        if res.get("code") == 0:
            chunks = []
            for data in (res.get("data") or {}).get("chunks") or []:
                chunk = Chunk(self.rag, data)
                chunks.append(chunk)
            return chunks
        raise Exception(res.get("message"))  # noqa: TRY002

    def add_chunk(self, content: str, important_keywords: list[str] | None = None, questions: list[str] | None = None, image_base64: str | None = None, *, tag_kwd: list[str] | None = None):
        if tag_kwd is None:
            tag_kwd = []
        if questions is None:
            questions = []
        if important_keywords is None:
            important_keywords = []
        body = {"content": content, "important_keywords": important_keywords, "tag_kwd": tag_kwd, "questions": questions}
        if image_base64 is not None:
            body["image_base64"] = image_base64
        res = self.post(f"/datasets/{self.dataset_id}/documents/{self.id}/chunks", body)
        res = res.json()
        if res.get("code") == 0:
            return Chunk(self.rag, res["data"].get("chunk"))
        raise Exception(res.get("message"))  # noqa: TRY002

    def delete_chunks(self, ids: list[str] | None = None, delete_all: bool = False):
        res = self.rm(f"/datasets/{self.dataset_id}/documents/{self.id}/chunks", {"chunk_ids": ids, "delete_all": delete_all})
        res = res.json()
        if res.get("code") != 0:
            raise Exception(res.get("message"))  # noqa: TRY002
