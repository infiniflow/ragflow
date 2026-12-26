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

export interface IMessageInfo {
  message_id: number;
  message_type: 'raw' | 'memory_facts' | 'observation' | 'memory_topics';
  source_id: string | '-';
  user_id: string;
  agent_id: string;
  agent_name: string;
  session_id: string;
  valid_at: string;
  invalid_at: string;
  forget_at: string;
  status: boolean;
  consolidated_at?: string;
  observation_id?: string;
  extract?: Omit<IMessageInfo, 'task'>[];
  task: {
    chunk_ids: string;
    create_time: number;
    digest: string;
    doc_id: string;
    from_page: number;
    id: string;
    progress: number;
    progress_msg: string;
  };
}

export type MemoryConsolidationStatus =
  | 'idle'
  | 'pending'
  | 'running'
  | 'waiting'
  | 'exhausted'
  | 'failed';

export interface IMemoryConsolidation {
  status: MemoryConsolidationStatus;
  consolidated_at: string | null;
  attempt_count: number;
  last_error: string;
  // Rows a pass marked and gave up on. A single bad row does not fail the pass,
  // so this count (not the status) is what makes "retry failed rows" actionable.
  failed_rows?: number;
}

export interface IMemoryObservation {
  id: string;
  message_id: number;
  message_type: 'observation';
  content: string;
  // The merge partition the observation belongs to (world|assistant : statement|procedure).
  merge_group: string;
  observation_key: string;
  proof_count: number;
  source_count: number;
  history: string[];
  valid_at: string;
  consolidated_at: string;
  status: boolean;
}

export interface IMessageTableProps {
  messages: { message_list: Array<IMessageInfo>; total_count: number };
  storage_type: string;
  observations?: IMemoryObservation[];
  consolidation?: IMemoryConsolidation;
}

export interface IMessageContentProps {
  content: string;
  content_embed: string;
}
