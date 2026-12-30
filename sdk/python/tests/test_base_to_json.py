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

from ragflow_sdk.modules.base import Base
from ragflow_sdk.modules.session import Session


def test_to_json_omits_name_mangled_private_attributes():
    session = Session(
        rag=object(),
        res_dict={"id": "s1", "name": "chat", "chat_id": "c1", "_id": "mongo"},
    )
    payload = session.to_json()
    # Session.__session_type is internal state, stored name-mangled as
    # _Session__session_type; it must not leak into the serialized form.
    assert "_Session__session_type" not in payload
    assert payload["id"] == "s1"
    assert payload["name"] == "chat"
    # Single-underscore server fields are data, not private state.
    assert payload["_id"] == "mongo"


def test_to_json_omits_private_attributes_of_subclasses():
    class Widget(Base):
        def __init__(self, rag, res_dict):
            self.__token = "secret"
            super().__init__(rag, res_dict)

    widget = Widget(rag=object(), res_dict={"id": "w1", "nested": {"a": 1}})
    assert widget.to_json() == {"id": "w1", "nested": {"a": 1}}
