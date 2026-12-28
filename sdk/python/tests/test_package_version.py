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

import ragflow_sdk


def test_package_imports_without_distribution_metadata():
    # Importing from a source checkout (no installed distribution) must not
    # raise PackageNotFoundError; __version__ falls back to "unknown".
    assert isinstance(ragflow_sdk.__version__, str)
    assert ragflow_sdk.__version__
