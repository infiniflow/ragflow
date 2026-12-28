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
import { useCallback, useEffect, useState } from 'react';
import {
  type ChatStreamSession,
  useChatStreamStore,
} from '../chat-stream/store';

interface PredictionOptions {
  chatId?: string | null;
  sessionId?: string;
  lastTurnId?: string;
  shared?: boolean;
  disabled: boolean;
  setValue: (value: string) => void;
}

type Prediction = NonNullable<ChatStreamSession['prediction']>;
const store = useChatStreamStore.getState;

function usePredictionState({
  chatId,
  sessionId,
  lastTurnId,
  shared,
}: PredictionOptions) {
  const sharedTurnId = shared ? lastTurnId || undefined : undefined;
  const [local, setLocal] = useState<Prediction>();
  if (local?.turnId !== sharedTurnId)
    setLocal(sharedTurnId ? { turnId: sharedTurnId } : undefined);

  const prediction = useChatStreamStore((state) => {
    if (shared) return local;
    const entry = sessionId ? state.sessions[sessionId] : undefined;
    return entry?.chatId === chatId ? entry?.prediction : undefined;
  });
  // A late response must not replace a dismissed draft or a newer turn.
  const replace = useCallback(
    (expected: Prediction, text = '') => {
      const next = { turnId: expected.turnId, text };
      if (shared) {
        setLocal((current) => (current === expected ? next : current));
      } else {
        if (!sessionId || store().sessions[sessionId]?.prediction !== expected)
          return;
        store().patchSession(sessionId, { prediction: next });
      }
      return next;
    },
    [sessionId, shared],
  );
  return { prediction, replace };
}

export function useChatPrediction(options: PredictionOptions) {
  const { chatId, sessionId, lastTurnId, shared, disabled, setValue } = options;
  const visible = useDocumentVisibility() === 'visible';
  const { prediction, replace } = usePredictionState(options);
  const ready = !disabled && visible && prediction?.turnId === lastTurnId;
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
      const pending = replace(prediction);
      if (!pending) return;
      const text = await requestChatTurnText(
        chatId,
        sessionId,
        prediction.turnId,
        shared ? 'chatbotPrediction' : 'prediction',
      ).catch(() => undefined);
      if (text) replace(pending, text);
    }, 300);
    return () => window.clearTimeout(timer);
  }, [ready, chatId, sessionId, prediction, shared, replace]);

  const promptSuggestion = ready ? prediction?.text || undefined : undefined;
  return {
    promptSuggestion,
    onAcceptSuggestion: () => {
      if (promptSuggestion) setValue(promptSuggestion);
    },
    onDismissSuggestion: prediction
      ? () => void replace(prediction)
      : undefined,
  };
}
