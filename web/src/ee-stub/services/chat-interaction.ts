import type { ChatTurn } from '@/interfaces/database/chat';
import type { TurnOperation } from '@/interfaces/request/chat';

export const submitInteraction: (
  _chat: string,
  _session: string,
  _turn: string,
  _body: TurnOperation,
  _request?: string,
) => Promise<ChatTurn> = async () => ({ status: 'rejected' });
