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

import { ComparisonOperator } from '../agent';
import {
  getEquivalentListOperator,
  getMetadataTypeOperators,
  isKnownComparisonOperator,
  isMultiValueOperator,
  reshapeOperatorValue,
} from '../metadata';

describe('getMetadataTypeOperators', () => {
  it('offers membership through contains and in for a list, never equality', () => {
    const operators = getMetadataTypeOperators('list');

    expect(operators).not.toContain(ComparisonOperator.Equal);
    expect(operators).not.toContain(ComparisonOperator.NotEqual);
    expect(operators).toEqual(
      expect.arrayContaining([
        ComparisonOperator.Contains,
        ComparisonOperator.NotContains,
        ComparisonOperator.In,
        ComparisonOperator.NotIn,
        ComparisonOperator.Empty,
        ComparisonOperator.NotEmpty,
      ]),
    );
  });

  it('offers ordering operators for a number and no text operators', () => {
    const operators = getMetadataTypeOperators('number');

    expect(operators).toEqual(
      expect.arrayContaining([
        ComparisonOperator.GreatThan,
        ComparisonOperator.LessEqual,
      ]),
    );
    expect(operators).not.toContain(ComparisonOperator.Contains);
    expect(operators).not.toContain(ComparisonOperator.StartWith);
  });

  it('offers text operators for a string', () => {
    const operators = getMetadataTypeOperators('string');

    expect(operators).toEqual(
      expect.arrayContaining([
        ComparisonOperator.Equal,
        ComparisonOperator.Contains,
        ComparisonOperator.StartWith,
      ]),
    );
    expect(operators).not.toContain(ComparisonOperator.GreatThan);
  });

  it('offers ordering and set membership but no text operators for a time', () => {
    const operators = getMetadataTypeOperators('time');

    expect(operators).toEqual(
      expect.arrayContaining([
        ComparisonOperator.GreatEqual,
        ComparisonOperator.LessThan,
        ComparisonOperator.In,
        ComparisonOperator.NotIn,
      ]),
    );
    expect(operators).not.toContain(ComparisonOperator.Contains);
    expect(operators).not.toContain(ComparisonOperator.StartWith);
  });

  it('keeps every operator for an unknown type', () => {
    expect(getMetadataTypeOperators(undefined).length).toBeGreaterThan(
      getMetadataTypeOperators('list').length,
    );
    expect(getMetadataTypeOperators('unheard-of')).toContain(
      ComparisonOperator.Equal,
    );
  });
});

describe('isMultiValueOperator', () => {
  it('is true only for the set operators', () => {
    expect(isMultiValueOperator(ComparisonOperator.In)).toBe(true);
    expect(isMultiValueOperator(ComparisonOperator.NotIn)).toBe(true);
    expect(isMultiValueOperator(ComparisonOperator.Contains)).toBe(false);
    expect(isMultiValueOperator(undefined)).toBe(false);
  });
});

describe('isKnownComparisonOperator', () => {
  it('recognizes the operators the picker can label', () => {
    expect(isKnownComparisonOperator(ComparisonOperator.StartWith)).toBe(true);
    expect(isKnownComparisonOperator(ComparisonOperator.Contains)).toBe(true);
  });

  it('rejects a spelling the picker has no label for', () => {
    // An API client may write a legacy spelling; it cannot be rendered as an
    // option, so the condition is normalized instead of kept.
    expect(isKnownComparisonOperator('is')).toBe(false);
    expect(isKnownComparisonOperator('')).toBe(false);
    expect(isKnownComparisonOperator(undefined)).toBe(false);
  });
});

describe('getEquivalentListOperator', () => {
  it('turns equality into membership and its negation into absence', () => {
    // Membership is exact, not the substring match "contains" performs: "red"
    // must not start matching a list that holds "redwood".
    expect(getEquivalentListOperator(ComparisonOperator.Equal)).toBe(
      ComparisonOperator.In,
    );
    expect(getEquivalentListOperator(ComparisonOperator.NotEqual)).toBe(
      ComparisonOperator.NotIn,
    );
  });

  it('has no counterpart for operators a list shares', () => {
    expect(
      getEquivalentListOperator(ComparisonOperator.Contains),
    ).toBeUndefined();
    expect(getEquivalentListOperator(undefined)).toBeUndefined();
  });
});

describe('reshapeOperatorValue', () => {
  it('keeps a saved value when the operator still takes one value', () => {
    expect(reshapeOperatorValue('alice', ComparisonOperator.Contains)).toBe(
      'alice',
    );
    expect(reshapeOperatorValue(['alice'], ComparisonOperator.Contains)).toBe(
      'alice',
    );
  });

  it('turns a single value into a one-element set for the set operators', () => {
    expect(reshapeOperatorValue('alice', ComparisonOperator.In)).toEqual([
      'alice',
    ]);
    expect(
      reshapeOperatorValue(['alice', 'bob'], ComparisonOperator.In),
    ).toEqual(['alice', 'bob']);
  });

  it('uses the empty shape of the operator for a blank value', () => {
    expect(reshapeOperatorValue('', ComparisonOperator.Contains)).toBe('');
    expect(reshapeOperatorValue(undefined, ComparisonOperator.In)).toEqual([]);
  });
});
