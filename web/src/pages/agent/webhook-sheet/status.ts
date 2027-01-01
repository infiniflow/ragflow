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

import type { IWebhookTrace } from '@/interfaces/database/agent';

type WebhookTraceStatus = {
  status: 'running' | 'success' | 'fail';
  message?: string;
};

const FailedTerminalEvents = new Set([
  'error',
  'cancelled',
  'waiting_for_user',
]);

const getFailureMessage = (event: any) =>
  event?.data?.error ||
  event?.data?.message ||
  event?.data?.tips ||
  event?.message;

export const getTestWebhookTrace = (
  trace?: IWebhookTrace,
): IWebhookTrace | undefined => (trace?.is_test === true ? trace : undefined);

export const getWebhookTraceStatus = (
  trace?: Pick<IWebhookTrace, 'events' | 'finished'>,
): WebhookTraceStatus => {
  if (trace?.finished !== true) {
    return { status: 'running' };
  }

  const events = trace.events ?? [];
  const failureEvent = events.find(
    (event) => FailedTerminalEvents.has(event.event) || event.data?.error,
  );
  const finishedEvent = [...events]
    .reverse()
    .find((event) => event.event === 'finished');

  if (failureEvent || finishedEvent?.data?.success !== true) {
    return {
      status: 'fail',
      message: getFailureMessage(failureEvent),
    };
  }

  return { status: 'success' };
};
