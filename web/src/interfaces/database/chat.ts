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

import {
  ChatSessionSource,
  MessageType,
  WebSearchProvider,
} from '@/constants/chat';
import { IAttachment } from '@/hooks/use-send-message';
import type { IChunkImageRef } from './dataset';
import { IOntologyReceipt } from './ontology-retrieval';

export interface IDocumentDownloadInfo {
  doc_id: string;
  filename: string;
  mime_type: string;
  size?: number;
}

/**
 * The assistant's knowledge-layer setting.
 *
 * It is one of three layers that may declare the binding — request, agentic
 * template, assistant — and this is the assistant's, so it can only ever be an
 * override. `enabled: false` is not the same state as the key being absent: it
 * blocks a binding a deployment declared on the template, which is the only way
 * to turn the layer off for one assistant. `null` is the wire form of "no
 * assistant-level setting at all".
 */
export interface IOntologyBinding {
  model_id?: string;
  model_version?: number;
  knowledge_dataset_ids?: string[];
  enabled?: boolean;
  /** Adds the compiled hyperedge/fact-block section to each knowledge lookup. */
  hypergraph_recall?: boolean;
}

export interface AgenticRagOverride {
  content?: string;
  tools?: string[];
}

export interface AgenticRagTemplate {
  id: string;
  name: string;
  description: string;
  temperature?: number | null;
  tools: string[];
  content: string;
}

// Response of GET /api/v1/chats/:chat_id/agentic-rag
export interface IAgenticRagSettings {
  base_template: string;
  defaults: AgenticRagTemplate;
  override: AgenticRagOverride | null;
  effective: AgenticRagTemplate;
  available_tools: Array<{ name: string; description: string }>;
  using_defaults: boolean;
}

export interface PromptConfig {
  empty_response: string;
  parameters: Parameter[];
  prologue: string;
  system: string;
  tts?: boolean;
  quote: boolean;
  keyword: boolean;
  refine_multiturn: boolean;
  reasoning?: boolean;
  cross_languages?: Array<string>;
  agentic_rag?: AgenticRagOverride | null;
  anysearch_api_key?: string;
  automatio_api_key?: string;
  brave_api_key?: string;
  exa_api_key?: string;
  firecrawl_api_key?: string;
  keirolabs_api_key?: string;
  linkup_api_key?: string;
  octen_api_key?: string;
  olostep_api_key?: string;
  parallel_api_key?: string;
  perplexity_api_key?: string;
  querit_api_key?: string;
  search1api_api_key?: string;
  searchapi_api_key?: string;
  serply_api_key?: string;
  specstream_api_key?: string;
  tapline_api_key?: string;
  tavily_api_key?: string;
  youcom_api_key?: string;
  web_search_provider?: WebSearchProvider;
  /** The knowledge layer to read, or null to leave the template's default in force. */
  ontology?: IOntologyBinding | null;
}

export interface Parameter {
  key: string;
  optional: boolean;
}

export interface LlmSetting {
  Creative: Variable;
  Custom: Variable;
  Evenly: Variable;
  Precise: Variable;
}

export interface Variable {
  frequency_penalty?: number;
  repetition_penalty?: number;
  max_tokens?: number;
  presence_penalty?: number;
  temperature?: number;
  top_p?: number;
  thinking?: 'default' | 'enabled' | 'disabled';
  tenant_llm_id?: string;
  model_type?: string;
}

export interface IDialog {
  config_version?: string;
  create_date: string;
  create_time: number;
  description: string;
  icon: string;
  id: string;
  dialog_id?: string;
  dataset_ids: string[];
  kb_names: string[];
  language: string;
  llm_id: string;
  tenant_llm_id?: string;
  llm_setting: Variable;
  llm_setting_type?: string;
  name: string;
  prompt_config: PromptConfig;
  prompt_type: string;
  status: string;
  tenant_id: string;
  user_id?: string;
  update_date: string;
  update_time: number;
  keywords_similarity_weight?: number;
  similarity_threshold: number;
  top_k: number;
  top_n: number;
  meta_data_filter?: MetaDataFilter;
  operator_permission: number;
  nickname: string;
  prefetch_size: number;
  rerank_candidates_count: number;
  rerank_id?: string;
  tenant_rerank_id?: string;
  decision_id?: string | null;
  tenant_decision_id?: string | null;
}

export interface MetaDataFilter {
  manual: Manual[];
  method: string;
}

interface Manual {
  key: string;
  op: string;
  value: string;
}

export interface IConversation {
  active_turn_id?: string;
  create_date: string;
  create_time: number;
  chat_id: string;
  id: string;
  user_id?: string;
  avatar: string;
  messages: Message[];
  name: string;
  source: ChatSessionSource;
  update_date: string;
  update_time: number;
  is_new: true;
}

export type TurnPhase =
  | 'starting'
  | 'running'
  | 'waiting_input'
  | 'stopping'
  | 'recovering'
  | 'completed'
  | 'failed'
  | 'interrupted'
  | 'rejected';

export interface TurnCapabilities {
  interrupt: boolean;
  steer: boolean;
  ask_user: boolean;
}

export interface TurnQuestion {
  id: string;
  header: string;
  question: string;
  isOther: boolean;
  isSecret?: boolean;
  options?: { label: string; description: string }[];
}

export interface TurnInteraction {
  kind: 'steer' | 'question' | 'question_resolved';
  status: string;
  summary?: string;
  request_id?: string;
  operation_id?: string;
  questions?: TurnQuestion[];
}

export interface TurnBlock {
  block_id: string;
  attempt_id: string;
  kind: 'answer' | 'reasoning' | 'tool' | 'interaction' | 'error' | 'truncated';
  text?: string;
  call_id?: string;
  tool?: string;
  stage?: string;
  args?: string;
  duration_ms?: number;
  exit_code?: number;
  summary?: string;
  status?: string;
  interaction?: TurnInteraction;
  error_code?: string;
  message?: string;
  omitted_blocks?: number;
  omitted_bytes?: number;
}

export interface TurnView {
  version: 1;
  turn_id: string;
  phase: TurnPhase;
  elapsed_ms?: number;
  blocks: TurnBlock[];
}

export interface ChatTurn {
  title_pending?: boolean;
  id?: string;
  mode_fallback?: { reason: string; actual_mode: string };
  queue_enabled?: boolean;
  turn_id?: string;
  attempt_id?: string;
  turn_view_version?: number;
  turn_view?: TurnView;
  has_turn_view?: boolean;
  capabilities?: TurnCapabilities;
  phase?: TurnPhase;
  status?: string;
  saved?: boolean;
  released?: boolean;
  creation?: 'created' | 'rejected' | 'deleted' | 'not_found' | 'unknown';
  error_code?: string;
  interaction?: TurnInteraction;
  operations?: Record<string, string>;
  incomplete?: boolean;
}

export interface Message extends ChatTurn {
  content: string;
  role: MessageType;
  doc_ids?: string[];
  prompt?: string;
  reference?: IReference;
  id?: string;
  audio_binary?: string;
  data?: any;
  files?: (File | UploadResponseDataType)[];
  chatBoxId?: string;
  attachment?: IAttachment;
  downloads?: IDocumentDownloadInfo[];
  usage?: ITurnUsage;
  elapsed_ms?: number;
}

export interface IReferenceChunk {
  citation_id?: string;
  id: string;
  chunk_id?: string;
  content: null;
  content_with_weight?: string;
  document_id: string;
  doc_id?: string;
  document_name: string;
  docnm_kwd?: string;
  dataset_id: string;
  kb_id?: string;
  image_id: string;
  img_id?: string;
  image_refs?: IChunkImageRef[];
  similarity: number;
  vector_similarity: number;
  term_similarity: number;
  positions: number[][];
  doc_type?: string;
}

export interface IReference {
  chunks: IReferenceChunk[];
  doc_aggs: Docagg[];
  total: number;
  /**
   * The knowledge layer's receipt for this answer, when the turn read one.
   * Absent means the turn ran without the layer, never "nothing to report".
   */
  ontology?: IOntologyReceipt | null;
}

export interface IReferenceObject {
  chunks: Record<string, IReferenceChunk>;
  doc_aggs: Record<string, Docagg>;
}

/** One turn's token cost, reported by a final response or a history message. */
export interface ITurnUsage {
  prompt_tokens: number;
  cached_input_tokens?: number;
  completion_tokens: number;
  total_tokens: number;
}

export interface IAnswer extends ChatTurn {
  answer: string;
  attachment?: IAttachment;
  downloads?: IDocumentDownloadInfo[];
  reference?: IReference;
  conversationId?: string;
  prompt?: string;
  id?: string;
  audio_binary?: string;
  data?: any;
  chatBoxId?: string;
  /** Present when the final response reports token usage. */
  usage?: ITurnUsage;
  elapsed_ms?: number;
}

export interface Docagg {
  count: number;
  doc_id: string;
  doc_name: string;
  url?: string;
}

// interface Chunk {
//   chunk_id: string;
//   content_ltks: string;
//   content_with_weight: string;
//   doc_id: string;
//   docnm_kwd: string;
//   img_id: string;
//   important_kwd: any[];
//   kb_id: string;
//   similarity: number;
//   term_similarity: number;
//   vector_similarity: number;
// }

export interface IToken {
  key_id: string;
  create_date: string;
  create_time: number;
  tenant_id: string;
  token: string;
  update_date?: any;
  update_time?: any;
  beta: string;
}

export interface IStats {
  pv: [string, number][];
  uv: [string, number][];
  speed: [string, number][];
  tokens: [string, number][];
  round: [string, number][];
  thumb_up: [string, number][];
}

export interface IExternalChatInfo {
  avatar?: string;
  title: string;
  prologue?: string;
  has_tavily_key?: boolean;
  has_web_search_provider?: boolean;
  llm_id?: string;
}

export interface IMessage extends Message {
  id: string;
  /** Stable client-side key so virtualizer identity survives server ID assignment. */
  clientKey?: string;
  awaitingServerId?: boolean;
  conversationId?: string; // To distinguish which conversation the message belongs to
}

export interface IClientConversation extends IConversation {
  messages: IMessage[];
}

export interface UploadResponseDataType {
  created_at: number;
  created_by: string;
  extension: string;
  id: string;
  mime_type: string;
  name: string;
  preview_url: null;
  size: number;
}
