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
        # capture it before the whitelist below pops unknown keys.
        docnm = res_dict.get("docnm_kwd")
        if isinstance(docnm, (list, tuple)):
            docnm = next((item for item in docnm if isinstance(item, str) and item), "")
        self.docnm_kwd = docnm if isinstance(docnm, str) else ""
        doc_type = res_dict.get("doc_type_kwd")
        self.doc_type = doc_type if isinstance(doc_type, str) else ""
        optional_fields = ("compile_kwd", "source_doc_ids", "image_refs", "matched_image_descriptions")
        # Retrieval also sends mom_id for ordinary text chunks.
        if res_dict.get("source_image_id"):
            optional_fields += ("source_image_id", "mom_id")
        for k in list(res_dict.keys()):
            if k not in self.__dict__ and k not in optional_fields:
                res_dict.pop(k)
        super().__init__(rag, res_dict)

        # Normalized payloads may carry chunk_id / document_keyword instead
        # of the raw id / docnm_kwd keys; handle both spellings. Base copies
        # payload values verbatim, so list-valued name fields (docnm_kwd can
        # be a list) must be flattened back to a string here.
        if not self.id:
            self.id = self.chunk_id
        if not self.chunk_id:
            self.chunk_id = self.id
        for attr in ("document_name", "document_keyword", "docnm_kwd"):
            value = getattr(self, attr, "")
            if isinstance(value, (list, tuple)):
                value = next((item for item in value if isinstance(item, str) and item), "")
            setattr(self, attr, value if isinstance(value, str) else "")
        # for backward compatibility
        if not self.document_name:
            self.document_name = self.document_keyword or self.docnm_kwd

    def update(self, update_message: dict):
        res = self.patch(f"/datasets/{self.dataset_id}/documents/{self.document_id}/chunks/{self.id}", update_message)
        res = res.json()
        if res.get("code") != 0:
            raise ChunkUpdateError(code=res.get("code"), message=res.get("message"), details=res.get("details"))
