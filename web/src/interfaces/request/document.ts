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

export interface IChangeParserConfigRequestBody {
  pages?: number[][];
  chunk_token_num?: number;
  layout_recognize?: string;
  delimiter?: string;
  auto_keywords?: number;
  auto_questions?: number;
  image_table_context_window?: number;
  image_context_size?: number;
  table_context_size?: number;
  compilation_template_group_id?: string[];
  // Metadata fields
  metadata?: Array<{
    key?: string;
    description?: string;
    enum?: string[];
  }>;
  built_in_metadata?: Array<{
    key?: string;
    description?: string;
    enum?: string[];
  }>;
  enable_metadata?: boolean;
}

export interface IChangeParserRequestBody {
  parser_id: string;
  pipeline_id?: string;
  // Pins a specific dataflow canvas version (design section 5 sticky snapshot).
  // Empty/omitted means the latest published version is used at runtime.
  pipeline_version_id?: string;
  // 1 = BuiltIn (parser_id), 2 = Pipeline (pipeline_id); omitted = unspecified.
  parse_type?: number;
  doc_id?: string;
  parser_config: IChangeParserConfigRequestBody;
  // What the operator tabs started from, in the same shape. The server reads it
  // while it computes the state's diff on write; it is not stored.
  parser_config_defaults?: IChangeParserConfigRequestBody;
}
