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

export interface ITestRetrievalRequestBody {
  question: string;
  page_size: number;
  rerank_candidates_count: number;
  similarity_threshold: number;
  keywords_similarity_weight: number;
  rerank_id?: string;
  highlight?: boolean;
  kb_id?: string[];
  meta_data_filter?: {
    logic?: string;
    method?: string;
    manual?: Array<{
      key: string;
      op: string;
      value: string;
    }>;
    semi_auto?: string[];
  };
}

export interface IFetchKnowledgeListRequestBody {
  owner_ids?: string[];
}

export interface IFetchKnowledgeListRequestParams {
  id?: string;
  page?: number;
  page_size?: number;
  keywords?: string;
  owner_ids?: string[];
  access_user_id?: string;
  parser_id?: string;
}

export interface IFetchDocumentListRequestBody {
  suffix?: string[];
  run_status?: string[];
  permissions?: string;
  return_empty_metadata?: boolean;
  metadata?: Record<string, string[]>;
  ids?: string[];
  // Folder navigation over a zero-copy source; empty means the source root.
  parent_path?: string;
}

export interface IFetchArtifactListRequestParams {
  page?: number;
  page_size?: number;
  keywords?: string;
  page_type?: string;
  topic?: string;
}

export interface IFetchArtifactTopicListRequestParams {
  page?: number;
  page_size?: number;
  keywords?: string;
}

export interface IFetchArtifactGraphRequestParams {
  node?: string;
  keywords?: string;
  top_n?: number;
}

export interface IUpdateArtifactPageRequestBody {
  content_md: string;
  outlinks?: string[];
  comments: string;
  title?: string;
}

export interface IUpdateArtifactPageRequestParams {
  pageType: string;
  slug: string;
  body: IUpdateArtifactPageRequestBody;
}
