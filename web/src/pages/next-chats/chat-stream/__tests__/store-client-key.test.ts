import { MessageType } from '@/constants/chat';
import { buildMessageUuidWithRole } from '@/utils/chat';
import { useChatStreamStore } from '../store';

describe('chat stream stable clientKey', () => {
  beforeEach(() => {
    useChatStreamStore.setState({ sessions: {} });
  });

  it('keeps virtualizer item keys stable when server assigns answer.id on first SSE frame', () => {
    const store = useChatStreamStore.getState();
    const sessionId = 'session-1';
    store.ensureSession(sessionId, 'chat-1');
    store.appendQuestion(sessionId, {
      id: 'client-uuid-1',
      role: MessageType.User,
      content: 'Find LB99',
      conversationId: sessionId,
    });

    const before = useChatStreamStore.getState().sessions[sessionId].messages;
    const beforeKeys = before.map((m) => buildMessageUuidWithRole(m));
    expect(beforeKeys).toEqual([
      'user_client-uuid-1',
      'assistant_client-uuid-1',
    ]);

    const controller = new AbortController();
    store.beginStream(sessionId, controller);
    store.applyAnswer(
      sessionId,
      {
        id: 'server-turn-id-99',
        answer: 'Searching...',
      },
      controller,
    );

    const after = useChatStreamStore.getState().sessions[sessionId].messages;
    expect(after.map((m) => m.id)).toEqual([
      'server-turn-id-99',
      'server-turn-id-99',
    ]);
    expect(after.map((m) => buildMessageUuidWithRole(m))).toEqual(beforeKeys);

    store.endStream(sessionId, controller);

    // Server refresh after stream end preserves clientKey too.
    store.hydrateFromServer(sessionId, [
      { id: 'server-turn-id-99', role: MessageType.User, content: 'Find LB99' },
      {
        id: 'server-turn-id-99',
        role: MessageType.Assistant,
        content: 'Final answer',
      },
    ]);

    const hydrated = useChatStreamStore.getState().sessions[sessionId].messages;
    expect(hydrated.map((m) => buildMessageUuidWithRole(m))).toEqual(
      beforeKeys,
    );
  });
});
