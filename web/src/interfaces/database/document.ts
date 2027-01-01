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

import { IngestionTaskStatus, RunningStatus } from '@/constants/knowledge';
import { IngestionEventItem } from './ingestion';

export interface IApplyDatasetParserConfigResult {
  dataset_id: string;
  total_documents: number;
  updated_documents: number;
  unchanged_documents: number;
}

export interface IDocumentInfo {
  // chunk_num: number;
  create_date: string;
  create_time: number;
  created_by: string;
  nickname: string;
  id: string;
  dataset_id: string;
  user_id?: string;
  location: string;
  name: string;
  parser_config: IParserConfig;
  // parser_id: string;
  pipeline_id: string;
  pipeline_name: string;
  // Pinned dataflow canvas version; empty when the latest version is used
  // (design section 5 sticky snapshot). Outdated/Missing flags come from the
  // dataset/document read path (design section 6.2/6.3).
  pipeline_version_id?: string;
  pipeline_version_outdated?: boolean;
  process_begin_at?: string;
  process_begin_time?: number;
  process_duration: number;
  progress: number;
  progress_msg: string;
  latest_ingestion_event?: IngestionEventItem | null;
  // Python backend only. The Go backend removed this field and reports
  // parsing state exclusively through ingestion_status.
  run?: RunningStatus;
  ingestion_status?: IngestionTaskStatus;
  size: number;
  source_type: string;
  // Path inside a zero-copy source (local folder). Empty for uploaded documents.
  source_locator?: string;
  // A synthetic row the dataset page injects so folders and files share one
  // table, the way the file manager lists them.
  is_folder?: boolean;
  status: string;
  suffix: string;
  thumbnail: string;
  token_num: number;
  type: string;
  update_date: string;
  update_time: number;
  meta_fields?: Record<string, any>;
  chunk_method: string;
  chunk_count: number;
  operator_permission?: number;
}

export interface IParserConfig {
  delimiter?: string;
  layout_recognize?: string;
  pages?: any[];
  chunk_token_num?: number;
  auto_keywords?: number;
  auto_questions?: number;
  image_context_window?: number;
  image_table_context_window?: number;
  image_context_size?: number;
  table_context_size?: number;
  mineru_parse_method?: 'auto' | 'txt' | 'ocr';
  mineru_formula_enable?: boolean;
  mineru_table_enable?: boolean;
  mineru_lang?: string;
  entity_types?: string[];
  metadata?: Array<{
    key?: string;
    description?: string;
    enum?: string[];
  }>;
  enable_metadata?: boolean;
  compilation_template_group_id?: string[];
}

export type IDocumentInfoFilter = {
  run_status: Record<string, number>;
  suffix: Record<string, number>;
  metadata: Record<string, Record<string, number>>;
  permission?: Array<{ id: string; count: number }>;
};
