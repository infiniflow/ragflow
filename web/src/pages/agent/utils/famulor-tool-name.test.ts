/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import { isFamulorOperator, isFamulorToolRecord } from "./famulor-tool-name";

describe("isFamulorOperator", () => {
  it.each(["Famulor", "famulor", " famulor ", "FAMULOR"])(
    "accepts the Famulor name %p",
    (name) => {
      expect(isFamulorOperator(name)).toBe(true);
    },
  );

  it.each(["famulor_search", "google", "", undefined, 5])(
    "rejects %p",
    (name) => {
      expect(isFamulorOperator(name)).toBe(false);
    },
  );
});

describe("isFamulorToolRecord", () => {
  it.each([
    [{ component_name: "Famulor" }, true],
    [{ component_name: " famulor " }, true],
    [{ component_name: "CustomTool", function_name: "famulor" }, true],
    [{ component_name: "Agent", function_name: "famulor" }, false],
    [{ component_name: "Retrieval", function_name: "famulor" }, false],
    [{ component_name: "Bing", function_name: "web_lookup" }, false],
  ])("%j -> %s", (tool, expected) => {
    expect(isFamulorToolRecord(tool)).toBe(expected);
  });
});
