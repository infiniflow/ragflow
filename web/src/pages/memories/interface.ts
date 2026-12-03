export interface CreateMemoryResponse {
  id: string;
  name: string;
  description: string;
}

export interface MemoryListParams {
  keywords?: string;
  parser_id?: string;
  page?: number;
  page_size?: number;
  orderby?: string;
  desc?: boolean;
  owner_ids?: string[];
}
export type MemoryType =
  | 'raw'
  | 'semantic'
  | 'episodic'
  | 'procedural'
  | 'memory_facts';
export type StorageType = 'table' | 'graph';
export type Permissions = 'me' | 'team';
export type ForgettingPolicy = 'FIFO' | 'LRU';
export interface ICreateMemoryProps {
  name: string;
  // Which extraction shapes this memory runs. semantic/episodic/procedural are
  // the three shapes of the memory_notes pipeline and are the default;
  // memory_facts is a separate pipeline and is opt-in. raw is always stored and
  // is added by the server, so it is not expected here.
  memory_type?: MemoryType[];
  embd_id: string;
  llm_id: string;
  // Optional decision model: it pre-screens consolidation and reranks recall.
  // Empty means "screen nothing" and keep the fused recall order.
  decision_id?: string;
  // Optional reranking model, reached only when no decision model is set.
  rerank_id?: string;
}
export interface IMemory extends ICreateMemoryProps {
  id: string;
  avatar: string;
  operator_permission?: number;
  tenant_id: string;
  user_id?: string;
  nickname?: string;
  storage_type: StorageType;
  permissions: Permissions;
  description: string;
  memory_size: number;
  forgetting_policy: ForgettingPolicy;
  temperature: string;
  system_prompt: string;
  user_prompt: string;
  create_date: string;
  create_time: number;
}
export interface MemoryListResponse {
  code: number;
  data: {
    memory_list: Array<IMemory>;
    total_count: number;
  };
  message: string;
}

export interface MemoryFiltersResponse {
  filter: {
    owner: Array<{ id: string; label: string; count: number }>;
    memory_type: Array<{ id: string; label: string; count: number }>;
    storage_type: Array<{ id: string; label: string; count: number }>;
  };
  total: number;
}

export interface DeleteMemoryProps {
  memory_id: string;
}

export interface DeleteMemoryResponse {
  code: number;
  message: string;
}

export interface IllmSettingProps {
  llm_id: string;
  parameter: string;
  temperature?: number;
  top_p?: number;
  frequency_penalty?: number;
  presence_penalty?: number;
}
interface IllmSettingEnableProps {
  temperatureEnabled?: boolean;
  topPEnabled?: boolean;
  presencePenaltyEnabled?: boolean;
  frequencyPenaltyEnabled?: boolean;
}
export interface IMemoryAppDetailProps {
  avatar: any;
  created_by: string;
  description: string;
  id: string;
  name: string;
  memory_config: {
    cross_languages: string[];
    doc_ids: string[];
    chat_id: string;
    highlight: boolean;
    kb_ids: string[];
    keyword: boolean;
    query_mindmap: boolean;
    related_memory: boolean;
    rerank_id: string;
    use_rerank?: boolean;
    similarity_threshold: number;
    summary: boolean;
    llm_setting: IllmSettingProps & IllmSettingEnableProps;
    top_k: number;
    use_kg: boolean;
    vector_similarity_weight: number;
    web_memory: boolean;
    chat_settingcross_languages: string[];
    meta_data_filter?: {
      method: string;
      manual: { key: string; op: string; value: string }[];
    };
  };
  tenant_id: string;
  update_time: number;
}

export interface MemoryDetailResponse {
  code: number;
  data: IMemoryAppDetailProps;
  message: string;
}

// export type IUpdateMemoryProps = Omit<IMemoryAppDetailProps, 'id'> & {
//   id: string;
// };
