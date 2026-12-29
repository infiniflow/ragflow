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

# Keep runtime validation when beartype is installed, while allowing slim
# SDK installs to import without the optional checker.
try:
    from beartype.claw import beartype_this_package

    beartype_this_package()
except ImportError:
    pass

import importlib.metadata

from .modules.agent import Agent
from .modules.chat import Chat
from .modules.chunk import Chunk
from .modules.dataset import DataSet
from .modules.document import Document
from .modules.memory import Memory
from .modules.session import Session
from .ragflow import RAGFlow

try:
    __version__ = importlib.metadata.version("ragflow-sdk")
except importlib.metadata.PackageNotFoundError:
    # Running from a source checkout without installing the distribution
    # (e.g. the SDK's own test suite) has no package metadata to read.
    __version__ = "unknown"

__all__ = ["Agent", "Chat", "Chunk", "DataSet", "Document", "Memory", "RAGFlow", "Session"]
