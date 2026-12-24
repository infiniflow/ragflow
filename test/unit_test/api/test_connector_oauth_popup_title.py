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

import ast
from pathlib import Path

MODULE_PATH = Path(__file__).resolve().parents[3] / "api" / "apps" / "restful_apis" / "connector_api.py"


def _product_name_namespace():
    """Load the product-name map and helper without importing the API module.

    Importing ``connector_api`` pulls in quart, redis and the document-store
    stack, so the two definitions are executed on their own, the way the other
    API tests read a function out of its file.
    """
    tree = ast.parse(MODULE_PATH.read_text(encoding="utf-8"), filename=str(MODULE_PATH))
    wanted = [
        node
        for node in tree.body
        if (isinstance(node, ast.Assign) and any(getattr(t, "id", "") == "_WEB_OAUTH_PRODUCT_NAMES" for t in node.targets))
        or (isinstance(node, ast.FunctionDef) and node.name == "_web_oauth_product_name")
    ]
    assert len(wanted) == 2, "expected the product-name map and the helper in connector_api.py"
    namespace = {}
    exec(compile(ast.fix_missing_locations(ast.Module(body=wanted, type_ignores=[])), str(MODULE_PATH), "exec"), namespace)
    return namespace


def test_google_drive_source_renders_the_product_name():
    # The route defaults type to "google-drive"; str.capitalize() on that value
    # produced "Google-google-drive Authorization" (issue #16871).
    product_name = _product_name_namespace()["_web_oauth_product_name"]
    assert product_name("google-drive") == "Google Drive"
    assert f"{product_name('google-drive')} Authorization" == "Google Drive Authorization"


def test_gmail_source_renders_the_product_name():
    product_name = _product_name_namespace()["_web_oauth_product_name"]
    assert product_name("gmail") == "Gmail"
    assert f"{product_name('gmail')} Authorization" == "Gmail Authorization"


def test_default_and_unknown_sources_never_produce_a_hyphenated_title():
    product_name = _product_name_namespace()["_web_oauth_product_name"]
    assert product_name("drive") == "Google Drive"
    assert product_name("GOOGLE-DRIVE") == "Google Drive"
    assert product_name("google_workspace") == "Google Workspace"
    assert product_name("") == "Google"
    assert product_name(None) == "Google"


def test_box_source_is_not_prefixed_with_google():
    # The Box callbacks render through the same helper; they used to read
    # "Google Box Authorization".
    product_name = _product_name_namespace()["_web_oauth_product_name"]
    assert f"{product_name('box')} Authorization" == "Box Authorization"


def test_popup_title_uses_the_product_name_helper():
    source = MODULE_PATH.read_text(encoding="utf-8")
    assert 'title=f"{_web_oauth_product_name(source)} Authorization",' in source
    assert 'title=f"Google {source.capitalize()} Authorization",' not in source
