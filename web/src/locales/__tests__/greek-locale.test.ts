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

import { LanguageAbbreviation } from '@/constants/common';

import { supportedLanguages } from '../config';
import el from '../el';
import en from '../en';

const flatten = (
  value: unknown,
  prefix = '',
  result: Record<string, unknown> = {},
): Record<string, unknown> => {
  if (Array.isArray(value)) {
    value.forEach((child, index) => {
      flatten(child, prefix ? `${prefix}.${index}` : `${index}`, result);
    });
  } else if (value && typeof value === 'object') {
    for (const [key, child] of Object.entries(value)) {
      flatten(child, prefix ? `${prefix}.${key}` : key, result);
    }
  } else if (prefix) {
    result[prefix] = value;
  }

  return result;
};

const placeholders = (value: unknown): string[] =>
  typeof value === 'string' ? (value.match(/\{\{[^{}]+\}\}/g) ?? []) : [];

describe('Greek locale consistency', () => {
  const english = flatten(en.translation);
  const greek = flatten(el.translation);

  it('has the same translation keys as English', () => {
    expect(Object.keys(greek).sort()).toEqual(Object.keys(english).sort());
  });

  it('preserves English interpolation placeholders', () => {
    const mismatches = Object.keys(english)
      .filter(
        (key) =>
          JSON.stringify(placeholders(greek[key]).sort()) !==
          JSON.stringify(placeholders(english[key]).sort()),
      )
      .map((key) => ({
        key,
        expected: placeholders(english[key]),
        received: placeholders(greek[key]),
      }));

    expect(mismatches).toEqual([]);
  });

  it('labels the 15-day weather period correctly', () => {
    expect(el.translation.flow.qWeatherTimePeriodOptions['15d']).toBe(
      '15 ημέρες',
    );
  });

  it('registers Greek in the lazy language loader', () => {
    expect(LanguageAbbreviation.El).toBe('el');
    expect(supportedLanguages.map(({ code }) => code)).toContain(
      LanguageAbbreviation.El,
    );
  });
});
