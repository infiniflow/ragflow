export interface IMessageInfo {
  message_id: number;
  message_type: 'semantic' | 'raw' | 'procedural';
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
  | 'failed';

export interface IMemoryConsolidation {
  status: MemoryConsolidationStatus;
  consolidated_at: string | null;
  attempt_count: number;
  last_error: string;
}

export interface IMemoryObservation {
  id: string;
  message_id: number;
  message_type: 'observation';
  content: string;
  pathway: string;
  observation_key: string;
  observation_scopes: string[];
  proof_count: number;
  source_count: number;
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
