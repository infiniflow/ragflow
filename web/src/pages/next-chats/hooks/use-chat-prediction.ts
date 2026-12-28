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

import { requestChatTurnText } from '@/services/next-chat-service';
import { useDocumentVisibility } from 'ahooks';
import { useEffect } from 'react';
import { useChatStreamStore } from '../chat-stream/store';

interface PredictionOptions {
  chatId?: string;
  sessionId?: string;
  lastTurnId?: string;
  shared?: boolean;
  blocked: boolean;
  hidden: boolean;
  setValue: (value: string) => void;
}

const store = useChatStreamStore.getState;

export function useChatPrediction({
  chatId,
  sessionId,
  lastTurnId,
  shared = false,
  blocked,
  hidden,
  setValue,
}: PredictionOptions) {
  const visible = useDocumentVisibility() === 'visible';
  // Shared Chat has its own SSE reader. Keep only its current draft in the store.
  useEffect(() => {
    if (!shared || !sessionId || !chatId || !lastTurnId) return;
    store().ensureSession(sessionId, chatId);
    store().patchSession(sessionId, { prediction: { turnId: lastTurnId } });
    return () => store().removeSessions([sessionId]);
  }, [shared, sessionId, chatId, lastTurnId]);

  const prediction = useChatStreamStore((state) => {
    const entry = sessionId ? state.sessions[sessionId] : undefined;
    return entry?.chatId === chatId && entry?.prediction?.turnId === lastTurnId
      ? entry?.prediction
      : undefined;
  });
  const ready = !blocked && visible;
  useEffect(() => {
    if (
      !ready ||
      !chatId ||
      !sessionId ||
      !prediction ||
      prediction.text !== undefined
    )
      return;
    const timer = window.setTimeout(async () => {
      // A response may arrive after navigation. Only write it to its original turn.
      if (store().sessions[sessionId]?.prediction !== prediction) return;
      const pending = { turnId: prediction.turnId, text: '' };
      store().patchSession(sessionId, { prediction: pending });
      try {
        const text = await requestChatTurnText(
          chatId,
          sessionId,
          prediction.turnId,
          shared ? 'chatbotPrediction' : 'prediction',
        );
        if (text && store().sessions[sessionId]?.prediction === pending)
          store().patchSession(sessionId, {
            prediction: { turnId: prediction.turnId, text },
          });
      } catch {
        // A missing draft must never interrupt the conversation.
      }
    }, 300);
    return () => window.clearTimeout(timer);
  }, [ready, chatId, sessionId, prediction, shared]);

  const promptSuggestion =
    ready && !hidden ? prediction?.text || undefined : undefined;
  return {
    promptSuggestion,
    onAcceptSuggestion: () => {
      if (promptSuggestion) setValue(promptSuggestion);
    },
    onDismissSuggestion:
      sessionId && prediction
        ? () => {
            if (store().sessions[sessionId]?.prediction === prediction)
              store().patchSession(sessionId, { prediction: undefined });
          }
        : undefined,
  };
}
