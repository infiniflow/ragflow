import { IAgentLogResponse } from '@/interfaces/database/agent';

export function useCanSendAgentSession(
  _session: (IAgentLogResponse & { is_new?: boolean }) | undefined,
  _isNew: boolean,
) {
  void _session;
  void _isNew;
  return true;
}
