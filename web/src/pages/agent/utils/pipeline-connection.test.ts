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

import { LucideIconMap } from '@/components/operator-icon';
import { Operator } from '@/constants/agent';
import en from '@/locales/en';
import zh from '@/locales/zh';
import { NodeMap, RestrictedUpstreamMap } from '../constant';
import { needsSingleStepDebugging, showCopyIcon } from './operator';
import {
  buildPipelineNextOperators,
  isChunkerOperator,
  isSingleInstanceOperator,
  isValidPipelineConnection,
} from './pipeline-connection';

describe('isChunkerOperator', () => {
  it('treats TokenChunker, TitleChunker, and TableChunker as chunkers', () => {
    expect(isChunkerOperator(Operator.TokenChunker)).toBe(true);
    expect(isChunkerOperator(Operator.TitleChunker)).toBe(true);
    expect(isChunkerOperator(Operator.TableChunker)).toBe(true);
  });

  it('excludes every other operator, including unexposed chunkers', () => {
    for (const op of [
      Operator.Parser,
      Operator.GeneralChunker,
      Operator.PageChunker,
      Operator.OneChunker,
      Operator.QAChunker,
      Operator.ManualChunker,
      Operator.Tokenizer,
      Operator.Extractor,
      Operator.Compiler,
      Operator.File,
    ]) {
      expect(isChunkerOperator(op)).toBe(false);
    }
  });
});

describe('isValidPipelineConnection', () => {
  it('allows a Parser to feed a canvas chunker', () => {
    expect(
      isValidPipelineConnection(Operator.Parser, Operator.TokenChunker),
    ).toBe(true);
    expect(
      isValidPipelineConnection(Operator.Parser, Operator.TitleChunker),
    ).toBe(true);
    expect(
      isValidPipelineConnection(Operator.Parser, Operator.TableChunker),
    ).toBe(true);
  });

  it('rejects a Parser feeding any non-chunker or unexposed chunker operator', () => {
    for (const op of [
      Operator.Tokenizer,
      Operator.Extractor,
      Operator.Compiler,
      Operator.Parser,
      Operator.GeneralChunker,
      Operator.PageChunker,
      Operator.OneChunker,
      Operator.QAChunker,
    ]) {
      expect(isValidPipelineConnection(Operator.Parser, op)).toBe(false);
    }
  });

  it('rejects a chunker feeding another chunker', () => {
    for (const [source, target] of [
      [Operator.TokenChunker, Operator.TitleChunker],
      [Operator.TokenChunker, Operator.TableChunker],
      [Operator.TitleChunker, Operator.TokenChunker],
      [Operator.TitleChunker, Operator.TableChunker],
      [Operator.TableChunker, Operator.TokenChunker],
      [Operator.TableChunker, Operator.TitleChunker],
      [Operator.TableChunker, Operator.TableChunker],
      [Operator.TokenChunker, Operator.TokenChunker],
    ] as const) {
      expect(isValidPipelineConnection(source, target)).toBe(false);
    }
  });

  it('allows a chunker to feed the next pipeline stages', () => {
    for (const chunker of [
      Operator.TokenChunker,
      Operator.TitleChunker,
      Operator.TableChunker,
    ]) {
      expect(isValidPipelineConnection(chunker, Operator.Extractor)).toBe(true);
      expect(isValidPipelineConnection(chunker, Operator.Compiler)).toBe(true);
      expect(isValidPipelineConnection(chunker, Operator.Tokenizer)).toBe(true);
    }
  });

  it('routes a memory pipeline from the conversation to the extractor', () => {
    expect(
      isValidPipelineConnection(Operator.Begin, Operator.MemoryMessage),
    ).toBe(true);
    expect(
      isValidPipelineConnection(Operator.MemoryMessage, Operator.Compiler),
    ).toBe(true);
    expect(
      isValidPipelineConnection(Operator.MemoryMessage, Operator.Parser),
    ).toBe(false);
    expect(
      isValidPipelineConnection(Operator.Parser, Operator.MemoryMessage),
    ).toBe(false);
  });

  it('does not feed the memory entry from a document node', () => {
    expect(
      isValidPipelineConnection(Operator.File, Operator.MemoryMessage),
    ).toBe(false);
  });

  it('enforces downstream stage order', () => {
    expect(isValidPipelineConnection(Operator.File, Operator.Parser)).toBe(
      true,
    );
    expect(
      isValidPipelineConnection(Operator.Tokenizer, Operator.Extractor),
    ).toBe(false);
    expect(
      isValidPipelineConnection(Operator.Extractor, Operator.Compiler),
    ).toBe(true);
  });
});

describe('isSingleInstanceOperator', () => {
  it('marks the one-instance pipeline operators', () => {
    expect(isSingleInstanceOperator(Operator.Parser)).toBe(true);
    expect(isSingleInstanceOperator(Operator.Tokenizer)).toBe(true);
    expect(isSingleInstanceOperator(Operator.Compiler)).toBe(true);
    expect(isSingleInstanceOperator(Operator.TokenChunker)).toBe(true);
    expect(isSingleInstanceOperator(Operator.TitleChunker)).toBe(true);
    expect(isSingleInstanceOperator(Operator.TableChunker)).toBe(true);
    expect(isSingleInstanceOperator(Operator.GeneralChunker)).toBe(true);
  });

  it('limits extraction to one instance and leaves agents unrestricted', () => {
    expect(isSingleInstanceOperator(Operator.Extractor)).toBe(true);
    expect(isSingleInstanceOperator(Operator.Agent)).toBe(false);
  });
});

describe('buildPipelineNextOperators', () => {
  const noOperator = () => false;

  it('offers both entry points when no source operator is known', () => {
    const hasExtractor = (operator: Operator) =>
      operator === Operator.Extractor;
    expect(
      buildPipelineNextOperators(undefined, hasExtractor).operators,
    ).toEqual([Operator.Parser, Operator.MemoryMessage]);
  });

  it('offers Compiler only when none is on the canvas', () => {
    const offered = buildPipelineNextOperators(
      Operator.TokenChunker,
      noOperator,
    ).operators;
    expect(offered).toContain(Operator.Compiler);

    const hasCompiler = (operator: Operator) => operator === Operator.Compiler;
    expect(
      buildPipelineNextOperators(Operator.TokenChunker, hasCompiler).operators,
    ).not.toContain(Operator.Compiler);
  });

  it.each([
    Operator.TokenChunker,
    Operator.TitleChunker,
    Operator.TableChunker,
  ])(
    'hides all chunker variants after Parser once %s is on the canvas',
    (presentChunker) => {
      const hasChunker = (operator: Operator) => operator === presentChunker;
      expect(
        buildPipelineNextOperators(Operator.Parser, hasChunker).operators,
      ).toEqual([]);
    },
  );

  it('offers all canvas chunker variants as first-level options after Parser', () => {
    const result = buildPipelineNextOperators(Operator.Parser, noOperator);
    expect(result.operators).toEqual([
      Operator.TokenChunker,
      Operator.TitleChunker,
      Operator.TableChunker,
    ]);
  });

  it('offers downstream stages after TableChunker', () => {
    expect(
      buildPipelineNextOperators(Operator.TableChunker, noOperator).operators,
    ).toEqual([Operator.Extractor, Operator.Compiler, Operator.Tokenizer]);
  });
});

describe('TableChunker canvas metadata', () => {
  it('wires chunkerNode rendering, icon, toolbar flags, upstream guard, and labels', () => {
    expect(NodeMap[Operator.TableChunker]).toBe('chunkerNode');
    expect(RestrictedUpstreamMap[Operator.TableChunker]).toEqual([
      Operator.Begin,
    ]);
    expect(needsSingleStepDebugging(Operator.TableChunker)).toBe(false);
    expect(showCopyIcon(Operator.TableChunker)).toBe(false);
    expect(LucideIconMap[Operator.TableChunker]).toBeDefined();
    expect(en.translation.flow.tableChunker).toBe('Table Chunker');
    expect(zh.translation.flow.tableChunker).toBe('Table Chunker');
    expect(en.translation.flow.tableChunkerDescription).not.toContain(
      'No additional configuration',
    );
    expect(zh.translation.flow.tableChunkerDescription).not.toContain(
      '无需额外配置',
    );
  });
});
