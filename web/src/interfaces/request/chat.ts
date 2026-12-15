export interface TurnOperation {
  attempt_id: string;
  operation_id: string;
  text?: string;
  answers?: Record<string, { answers: string[] }>;
  decline?: boolean;
}

export interface IFeedbackRequestBody {
  messageId?: string;
  thumbup?: boolean;
  feedback?: string;
}

export interface IAskRequestBody {
  question: string;
  kb_ids: string[];
  search_id?: string;
}
