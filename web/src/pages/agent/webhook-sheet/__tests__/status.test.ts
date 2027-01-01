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

import { getTestWebhookTrace, getWebhookTraceStatus } from '../status';

describe('getTestWebhookTrace', () => {
  test('keeps test traces and ignores production traces', () => {
    const trace = {
      webhook_id: 'run-1',
      events: [],
      next_since_ts: 1,
      finished: false,
      is_test: true,
    };

    expect(getTestWebhookTrace(trace)).toBe(trace);
    expect(getTestWebhookTrace({ ...trace, is_test: false })).toBeUndefined();
    expect(getTestWebhookTrace()).toBeUndefined();
  });
});

describe('getWebhookTraceStatus', () => {
  test('keeps loading and unfinished traces in the running state', () => {
    expect(getWebhookTraceStatus()).toEqual({ status: 'running' });
    expect(
      getWebhookTraceStatus({
        events: [],
        finished: false,
      }),
    ).toEqual({ status: 'running' });
  });

  test('reports success only for an explicit successful finished event', () => {
    expect(
      getWebhookTraceStatus({
        events: [{ event: 'finished', data: { success: true } }],
        finished: true,
      }),
    ).toEqual({ status: 'success' });

    expect(
      getWebhookTraceStatus({
        events: [],
        finished: true,
      }),
    ).toEqual({ status: 'fail', message: undefined });
  });

  test.each([
    ['error', { event: 'error', message: 'LLM failed' }, 'LLM failed'],
    [
      'cancelled',
      { event: 'cancelled', data: { message: 'Run cancelled' } },
      'Run cancelled',
    ],
    [
      'waiting for user',
      { event: 'waiting_for_user', data: { tips: 'Choose an option' } },
      'Choose an option',
    ],
    [
      'node failure',
      { event: 'node_finished', data: { error: 'Node failed' } },
      'Node failed',
    ],
  ])('reports %s terminal traces as failed', (_name, event, message) => {
    expect(
      getWebhookTraceStatus({
        events: [event, { event: 'finished', data: { success: false } }],
        finished: true,
      }),
    ).toEqual({ status: 'fail', message });
  });

  test('honors an unsuccessful finished event without a separate error', () => {
    expect(
      getWebhookTraceStatus({
        events: [{ event: 'finished', data: { success: false } }],
        finished: true,
      }),
    ).toEqual({ status: 'fail', message: undefined });
  });
});
