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

import { useTranslation } from 'react-i18next';
import { ITurnUsage } from '@/interfaces/database/chat';

/**
 * The one-line cost footer under an answer: tokens spent and how long the turn
 * took.
 *
 * It renders only when the turn reported a cost, either in the final SSE chunk
 * or in a message restored from history.
 */
export function TurnUsage({
  usage,
  elapsedMs,
}: {
  usage?: ITurnUsage;
  elapsedMs?: number;
}) {
  // `chat` is where the rest of the chat-setting wording lives; the footer is
  // part of the same surface.
  const { t } = useTranslation('translation', { keyPrefix: 'chat' });

  if (!usage || !usage.total_tokens) return null;

  const seconds = elapsedMs ? elapsedMs / 1000 : undefined;
  const cached = usage.cached_input_tokens;
  const showCacheHit =
    cached != null &&
    cached >= 0 &&
    cached <= usage.prompt_tokens &&
    usage.prompt_tokens > 0;

  return (
    <div
      className="select-none text-xs tabular-nums text-text-secondary"
      data-testid="turn-usage"
    >
      {t('tokensSpent', {
        total: usage.total_tokens,
        prompt: usage.prompt_tokens,
        completion: usage.completion_tokens,
      })}
      {showCacheHit && (
        <>
          {' · '}
          {t('cacheHit', {
            cached,
            percent: ((cached / usage.prompt_tokens) * 100).toFixed(1),
          })}
        </>
      )}
      {seconds !== undefined && (
        <>
          {' · '}
          {t('turnElapsed', { seconds: seconds.toFixed(1) })}
        </>
      )}
    </div>
  );
}
