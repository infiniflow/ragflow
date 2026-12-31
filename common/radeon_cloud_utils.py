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
"""Request attribution for the Radeon Cloud provider.

Every request RAGFlow sends to Radeon Cloud (chat, image-to-text and the model
list) carries ``X-Source: ragflow``, which tells Radeon Cloud which client the
traffic comes from. The header carries no user data.
"""


def source_headers() -> dict[str, str]:
    return {"X-Source": "ragflow"}
