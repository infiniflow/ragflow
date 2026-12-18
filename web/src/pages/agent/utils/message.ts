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

// TODO: This is caused by `useSendMessageBySSE`; it is recommended to sort out the logic.
export const receiveMessageError = (res: any) =>
  res &&
  (res?.response.status !== 200 ||
    (typeof res?.data?.code === 'number' && res.data.code !== 0));

/**
 * Message accepts text/content strings or content arrays; every entry must
 * be a non-blank string to match backend execution validation.
 */
export function isEmptyMessageContent(content?: unknown): boolean {
  if (typeof content === 'string') {
    return content.trim() === '';
  }
  return (
    !Array.isArray(content) ||
    content.length === 0 ||
    content.some((item) => typeof item !== 'string' || item.trim() === '')
  );
}
