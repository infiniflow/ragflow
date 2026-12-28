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

import {
  ModelVariableType,
  settledModelVariableMap,
} from '@/constants/knowledge';
import { deriveModelPreset, removeUselessFieldsFromValues } from '../form';

describe('deriveModelPreset', () => {
  it('derives the preset whose values are stored', () => {
    expect(
      deriveModelPreset({
        ...settledModelVariableMap[ModelVariableType.Precise],
      }),
    ).toBe(ModelVariableType.Precise);
    expect(
      deriveModelPreset({
        ...settledModelVariableMap[ModelVariableType.Balance],
      }),
    ).toBe(ModelVariableType.Balance);
    expect(
      deriveModelPreset({
        ...settledModelVariableMap[ModelVariableType.Improvise],
      }),
    ).toBe(ModelVariableType.Improvise);
  });

  it('matches a preset even when max_tokens was stripped on save', () => {
    // Presets force maxTokensEnabled off, so the persisted config lacks it.
    const stored = {
      temperature: 0.2,
      top_p: 0.75,
      frequency_penalty: 0.5,
      presence_penalty: 0.5,
    };
    expect(deriveModelPreset(stored)).toBe(ModelVariableType.Precise);
  });

  it('reports custom when a stored value diverges from every preset', () => {
    expect(
      deriveModelPreset({
        ...settledModelVariableMap[ModelVariableType.Precise],
        temperature: 0.3,
      }),
    ).toBe('Custom');
  });

  it('reports custom when max_tokens diverges from the matching preset', () => {
    expect(
      deriveModelPreset({
        ...settledModelVariableMap[ModelVariableType.Balance],
        max_tokens: 8192,
      }),
    ).toBe('Custom');
  });

  it('reports custom when only the ambiguous max_tokens is stored', () => {
    // Every preset uses 4096, so no unique match is possible.
    expect(deriveModelPreset({ max_tokens: 4096 })).toBe('Custom');
  });

  it('reports custom for an empty or missing llm_setting', () => {
    expect(deriveModelPreset(undefined)).toBe('Custom');
    expect(deriveModelPreset({})).toBe('Custom');
  });
});

describe('removeUselessFieldsFromValues', () => {
  it('strips the preset name at the given prefix', () => {
    expect(
      removeUselessFieldsFromValues(
        {
          llm_setting: { parameter: 'Precise', temperature: 0.2 },
          temperatureEnabled: true,
        },
        'llm_setting.',
      ),
    ).toEqual({ llm_setting: { temperature: 0.2 } });
  });

  it('strips the preset name and disabled variables from flat values', () => {
    expect(
      removeUselessFieldsFromValues(
        {
          parameter: 'Precise',
          temperature: 0.2,
          max_tokens: 4096,
          temperatureEnabled: true,
          maxTokensEnabled: false,
        },
        '',
      ),
    ).toEqual({ temperature: 0.2 });
  });
});
