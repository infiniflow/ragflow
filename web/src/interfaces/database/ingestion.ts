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

export interface IngestionEventItem {
  id: number;
  ts: string | number;
  event_type: number;
  component: string;
  phase: number;
  message: string;
  error_code?: string;
}

export interface IngestionMessagesResponse {
  run_count: number;
  items: IngestionEventItem[];
  oldest_id?: number;
  newest_id?: number;
  has_more_before: boolean;
  has_more_after: boolean;
  terminal: boolean;
}

export interface IngestionMessageParams {
  limit?: number;
  after_id?: number;
  before_id?: number;
}

export interface IngestionProgressResponse {
  status: string;
  phase?: string;
  stage?: string;
  unit?: string;
  current: number;
  total: number;
  percent: number;
  started_at?: string;
  duration_s: number;
  updated_at?: string;
  chunk_num: number;
  fallback: boolean;
}
