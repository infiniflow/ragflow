#
#  Copyright 2025 The InfiniFlow Authors. All Rights Reserved.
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
from .base import Base


def _first_str(value):
    if isinstance(value, (list, tuple)):
        return next((item for item in value if isinstance(item, str) and item), "")
    return value if isinstance(value, str) else ""


class ChunkUpdateError(Exception):
    def __init__(self, code=None, message=None, details=None):
        self.code = code
        self.message = message
        self.details = details
        super().__init__(message)


class Chunk(Base):
    def __init__(self, rag, res_dict):
        self.id = ""
        self.chunk_id = ""
        self.content = ""
        self.image_id = ""
        self.important_keywords = []
        self.tag_kwd = []
        self.questions = []
        self.create_time = ""
        self.create_timestamp = 0.0
        self.dataset_id = None
        self.document_name = ""
        self.document_keyword = ""
        self.document_id = ""
        self.available = True
        # Additional fields for retrieval results
        self.similarity = 0.0
        self.vector_similarity = 0.0
        self.term_similarity = 0.0
        self.positions = []
        # list-chunks sends the document name as docnm_kwd (str or list);
        # pop it before the whitelist below drops unknown keys.
        docnm = _first_str(res_dict.pop("docnm_kwd", ""))
        self.docnm_kwd = docnm
        self.doc_type = _first_str(res_dict.pop("doc_type_kwd", ""))
        optional_fields = ("compile_kwd", "source_doc_ids", "image_refs", "matched_image_descriptions")
        # Retrieval also sends mom_id for ordinary text chunks.
        if res_dict.get("source_image_id"):
            optional_fields += ("source_image_id", "mom_id")
        for k in list(res_dict.keys()):
            if k not in self.__dict__ and k not in optional_fields:
                res_dict.pop(k)
        super().__init__(rag, res_dict)
        # Retrieval returns "id"; list-chunks returns "chunk_id".
        self.id = self.id or self.chunk_id
        self.chunk_id = self.chunk_id or self.id
        self.document_keyword = _first_str(self.document_keyword) or docnm
        self.document_name = _first_str(self.document_name) or self.document_keyword

    def to_json(self):
        res = super().to_json()
        if getattr(self, "compile_kwd", None):
            res["compile_kwd"] = self.compile_kwd
        if getattr(self, "source_doc_ids", None):
            res["source_doc_ids"] = self.source_doc_ids
        if getattr(self, "source_image_id", None):
            res["source_image_id"] = self.source_image_id
        if getattr(self, "mom_id", None):
            res["mom_id"] = self.mom_id
        if getattr(self, "image_refs", None):
            res["image_refs"] = self.image_refs
        if getattr(self, "matched_image_descriptions", None):
            res["matched_image_descriptions"] = self.matched_image_descriptions
        return res

    def update(self, update_message):
        res = self.post("/datasets/{}/documents/{}/chunks/{}".format(self.dataset_id, self.document_id, self.id), update_message)
        if res.get("code") != 0:
            raise ChunkUpdateError(code=res.get("code"), message=res.get("message"), details=res)
        return True
