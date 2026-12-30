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

import importlib
import importlib.metadata

import ragflow_sdk


def _reload_with_version(monkeypatch, version):
    def fake_version(name):
        assert name == "ragflow-sdk"
        if isinstance(version, Exception):
            raise version
        return version

    monkeypatch.setattr(importlib.metadata, "version", fake_version)
    return importlib.reload(ragflow_sdk)


def test_version_falls_back_without_distribution_metadata(monkeypatch):
    # Importing from a source checkout (no installed distribution) must not
    # raise PackageNotFoundError; __version__ falls back to "unknown".
    try:
        module = _reload_with_version(
            monkeypatch,
            importlib.metadata.PackageNotFoundError("ragflow-sdk"),
        )
        assert module.__version__ == "unknown"
    finally:
        monkeypatch.undo()
        importlib.reload(ragflow_sdk)


def test_version_comes_from_distribution_metadata(monkeypatch):
    try:
        module = _reload_with_version(monkeypatch, "1.2.3")
        assert module.__version__ == "1.2.3"
    finally:
        monkeypatch.undo()
        importlib.reload(ragflow_sdk)
