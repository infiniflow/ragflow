import type { TurnInteraction } from '@/interfaces/database/chat';

const TurnQuestionCard: (props: {
  question: TurnInteraction;
  chatId: string;
  sessionId: string;
  turnId: string;
  attemptId: string;
}) => null = () => null;
export default TurnQuestionCard;
