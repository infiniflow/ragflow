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

import type {
  IAnswer,
  TurnBlock,
  TurnCapabilities,
} from '@/interfaces/database/chat';
import type { CompletionChunk } from '@/services/chat-completion-stream';
import { mergeAnswerChunk } from '@/utils/chat';

const disabled: TurnCapabilities = {
  interrupt: false,
  steer: false,
  ask_user: false,
};
const terminal = new Set(['completed', 'interrupted', 'failed', 'rejected']);

/** Per-request accumulator. Only snapshots published to Zustand escape. */
export class TurnStream {
  private seq = 0;
  private blocks: TurnBlock[] = [];
  private positions = new Map<string, number>();
  private answerId = '';
  private seenAttempts = new Set<string>();
  private text = '';
  private fields: Partial<IAnswer> = {};
  native = false;
  finished = false;
  incomplete = false;
  get turnId() {
    return this.fields.turn_id;
  }
  get phase() {
    return this.fields.phase;
  }
  get persisted() {
    return (
      this.native &&
      this.finished &&
      (this.phase === 'completed' || this.phase === 'interrupted') &&
      !this.incomplete &&
      this.fields.saved === true &&
      this.fields.released === true
    );
  }

  get canAdvance() {
    return this.persisted && this.fields.queue_enabled !== false;
  }

  private put(block: TurnBlock) {
    const key = block.attempt_id + '/' + block.block_id;
    const position = this.positions.get(key);
    if (position === undefined) {
      this.positions.set(key, this.blocks.length);
      this.blocks.push(block);
      return;
    }
    const previous = this.blocks[position];
    if (
      previous.kind === 'tool' &&
      previous.status !== 'running' &&
      block.status === 'running'
    )
      return;
    this.blocks[position] = { ...previous, ...block };
  }

  private closeAnswer() {
    if (this.text && this.answerId) {
      this.put({
        block_id: this.answerId,
        attempt_id: this.fields.attempt_id!,
        kind: 'answer',
        text: this.text,
      });
      this.text = '';
      this.answerId = '';
    }
  }

  push(frame: CompletionChunk): boolean {
    if (this.finished) return false;
    if (!this.seq && frame.turn_view_version === 1) this.native = true;
    if (!this.native) {
      this.text =
        frame.phase === 'failed' && frame.answer
          ? frame.answer
          : mergeAnswerChunk(this.text, frame);
      this.fields = { ...this.fields, ...frame };
      this.finished = frame.final === true;
      return true;
    }
    const {
      turn_id,
      attempt_id,
      seq,
      block_id,
      delta_kind,
      think_event,
      phase,
      interaction,
    } = frame;
    if (
      !turn_id ||
      !attempt_id ||
      !seq ||
      !Number.isSafeInteger(seq) ||
      (this.turnId && this.turnId !== turn_id) ||
      seq <= this.seq
    )
      return false;
    if (seq !== this.seq + 1) {
      this.incomplete = true;
      globalThis.performance?.mark?.('chat.turn.sequence-gap');
    }
    this.seq = seq;
    const newAttempt = attempt_id !== this.fields.attempt_id;
    if (newAttempt) {
      if (this.seenAttempts.has(attempt_id)) return false;
      this.closeAnswer();
      this.seenAttempts.add(attempt_id);
      this.blocks = this.blocks.map((block) =>
        block.status === 'running'
          ? { ...block, status: 'interrupted' }
          : block,
      );
      this.fields = {
        ...this.fields,
        attempt_id,
        capabilities: disabled,
        interaction: undefined,
      };
    }
    const requiresSnapshot = newAttempt || (phase && phase !== this.phase);
    if (requiresSnapshot && !frame.capabilities) this.incomplete = true;
    const capabilities =
      frame.capabilities ??
      (requiresSnapshot ? disabled : this.fields.capabilities);
    this.fields = {
      ...this.fields,
      ...frame,
      capabilities: this.incomplete ? disabled : capabilities,
    };
    if (frame.final) {
      this.finished = !!phase && terminal.has(phase);
      this.fields.capabilities = disabled;
      this.fields.interaction = undefined;
      if (frame.answer !== undefined) this.text = frame.answer;
      if (frame.turn_view?.turn_id === turn_id && frame.turn_view.version === 1)
        this.blocks = frame.turn_view.blocks;
      else this.incomplete = true;
      return true;
    }
    if (delta_kind === 'answer' && block_id) {
      if (this.answerId && this.answerId !== block_id) this.closeAnswer();
      this.answerId = block_id;
      this.text += frame.answer ?? '';
    } else if (block_id) {
      this.closeAnswer();
      if (think_event) {
        const status =
          think_event.status ??
          (think_event.kind === 'tool_call' ? 'running' : 'completed');
        this.put({
          ...think_event,
          status,
          block_id,
          attempt_id,
          kind: 'tool',
        });
      } else if (interaction) {
        this.put({ kind: 'interaction', interaction, block_id, attempt_id });
        if (interaction.kind === 'question_resolved')
          this.fields.interaction = undefined;
      } else if (delta_kind === 'reasoning' && frame.answer) {
        const pos = this.positions.get(attempt_id + '/' + block_id);
        const text = pos === undefined ? '' : (this.blocks[pos].text ?? '');
        this.put({
          kind: 'reasoning',
          block_id,
          attempt_id,
          text: text + frame.answer,
        });
      }
    }
    return true;
  }

  snapshot(): IAnswer {
    const data: IAnswer = { ...this.fields, answer: this.text };
    if (this.native && this.turnId && this.phase) {
      data.turn_view = {
        version: 1,
        turn_id: this.turnId,
        phase: this.phase,
        elapsed_ms: data.turn_view?.elapsed_ms,
        blocks: [...this.blocks],
      };
      data.incomplete = this.incomplete;
    }
    return data;
  }
}
