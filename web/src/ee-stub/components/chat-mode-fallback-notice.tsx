import type { ChatTurn } from '@/interfaces/database/chat';

export default function ChatModeFallbackNotice(_props: {
  fallback: ChatTurn['mode_fallback'];
}) {
  return null;
}
