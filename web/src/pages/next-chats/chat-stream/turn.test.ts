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

import { TurnStream } from './turn';
import frames from './turn.fixture.json';
import results from './turn-results.fixture.json';

type CompletionChunk =
  import('@/services/chat-completion-stream').CompletionChunk;

jest.mock('@/utils/chat', () => ({ mergeAnswerChunk: jest.fn() }));

const samples = frames as CompletionChunk[];
test('keeps the command preview and zero-valued result on the same step', () => {
  const stream = new TurnStream();
  stream.push(samples[0]);
  stream.push({
    ...samples[2],
    seq: 2,
    think_event: { kind: 'tool_call', stage: 'shell', args: 'date …' },
  });
  stream.push({
    ...samples[3],
    seq: 3,
    think_event: { kind: 'tool_result', exit_code: 0, duration_ms: 0 },
  });
  expect(stream.snapshot().turn_view?.blocks).toMatchObject([
    {
      stage: 'shell',
      args: 'date …',
      status: 'completed',
      exit_code: 0,
      duration_ms: 0,
    },
  ]);
});

test('keeps literal tags, resolves the waiting card and freezes on a saved failure', () => {
  const stream = new TurnStream();
  for (const frame of results.frames as CompletionChunk[]) {
    expect(stream.push(frame)).toBe(true);
    if (frame.seq === 2)
      expect(stream.snapshot().answer).toBe('<think>literal</think>');
    if (frame.seq === 3)
      expect(stream.snapshot().interaction?.questions?.length).toBe(1);
    if (frame.seq === 4) expect(stream.snapshot().interaction).toBeUndefined();
  }
  expect(stream.snapshot().answer).toBe('');
  expect(stream.snapshot().turn_view).toEqual(results.frames.at(-1)?.turn_view);
  expect(stream.canAdvance).toBe(false);
});
test('merges step updates before render and replaces the draft at the terminal frame', () => {
  const stream = new TurnStream();
  for (const frame of samples.slice(0, -1)) {
    expect(stream.push(frame)).toBe(true);
    expect(stream.push(frame)).toBe(false);
  }
  const before = stream.snapshot();
  expect(before.answer).toBe('本季度');
  expect(before.turn_view?.blocks).toMatchObject([
    { kind: 'reasoning', text: '先核对范围。' },
    { kind: 'tool', call_id: 'c1', status: 'completed' },
  ]);
  expect(before.capabilities?.interrupt).toBe(true);
  stream.push(samples.at(-1)!);
  expect(stream.canAdvance).toBe(true);
  expect(stream.snapshot().turn_view).toEqual(samples.at(-1)?.turn_view);
  expect(stream.snapshot().answer).toBe('本季度有两项风险。');
  expect(stream.push({ ...samples[4], seq: 7 })).toBe(false);
});

test('rejects a stale attempt, handles interaction resolution in the same window and pauses on a gap', () => {
  const stream = new TurnStream();
  stream.push(samples[0]);
  stream.push(samples[2]);
  expect(stream.incomplete).toBe(true);
  stream.push({ ...samples[2], seq: 4, attempt_id: 'p2', block_id: 'b2' });
  expect(stream.push({ ...samples[3], seq: 5 })).toBe(false);
  const frame = { turn_id: 't1', attempt_id: 'p2', block_id: 'q1' };
  stream.push({
    ...frame,
    seq: 6,
    interaction: { kind: 'question', request_id: 'q', status: 'waiting_input' },
  });
  stream.push({
    ...frame,
    seq: 7,
    interaction: {
      kind: 'question_resolved',
      request_id: 'q',
      status: 'accepted',
    },
  });
  expect(stream.snapshot().turn_view?.blocks).toMatchObject([
    { status: 'interrupted' },
    { status: 'running' },
    { interaction: { status: 'accepted' } },
  ]);
  expect(stream.snapshot().interaction).toBeUndefined();
  expect(stream.canAdvance).toBe(false);
});
