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

import type { KeyboardEvent } from 'react';

export function handleSuggestionKey(
  event: KeyboardEvent<HTMLTextAreaElement>,
  suggestion: string | undefined,
  accept: () => void,
  dismiss?: () => void,
) {
  if (event.nativeEvent.isComposing || event.keyCode === 229) return;
  if (event.key === 'Escape' && dismiss) {
    if (suggestion) event.preventDefault();
    dismiss();
  } else if (
    suggestion &&
    !event.shiftKey &&
    !event.ctrlKey &&
    !event.altKey &&
    !event.metaKey &&
    (event.key === 'Tab' || event.key === 'ArrowRight')
  ) {
    event.preventDefault();
    if (!event.repeat) accept();
  }
}
