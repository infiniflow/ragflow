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

import type { MetadataValueType } from '@/hooks/use-knowledge-request';
import { ComparisonOperator, SwitchOperatorOptions } from './agent';

const {
  Equal,
  NotEqual,
  GreatThan,
  GreatEqual,
  LessThan,
  LessEqual,
  Contains,
  NotContains,
  StartWith,
  EndWith,
  Empty,
  NotEmpty,
  In,
  NotIn,
} = ComparisonOperator;

/**
 * Operators each metadata field type supports. A list is a collection, so it
 * gets membership ("in") and a substring search ("contains") instead of
 * equality; "=" on a collection means membership, which is why a saved equality
 * is moved to "in" (see getEquivalentListOperator) and not to "contains". A
 * negative operator excludes a document whole. A time value is a timestamp
 * string: ordering and set membership, no text operators.
 */
export const MetadataTypeOperators: Record<
  MetadataValueType,
  ComparisonOperator[]
> = {
  string: [
    Equal,
    NotEqual,
    Contains,
    NotContains,
    StartWith,
    EndWith,
    Empty,
    NotEmpty,
    In,
    NotIn,
  ],
  number: [
    Equal,
    NotEqual,
    GreatThan,
    GreatEqual,
    LessThan,
    LessEqual,
    Empty,
    NotEmpty,
    In,
    NotIn,
  ],
  time: [
    Equal,
    NotEqual,
    GreatThan,
    GreatEqual,
    LessThan,
    LessEqual,
    Empty,
    NotEmpty,
    In,
    NotIn,
  ],
  list: [Contains, NotContains, In, NotIn, Empty, NotEmpty],
};

/**
 * Operators to offer for a field of the given type. An unknown type (the field
 * has no stored value yet and no declaration) keeps every operator, so a new
 * field is not restricted by a guess.
 */
export function getMetadataTypeOperators(
  type?: MetadataValueType | string,
): ComparisonOperator[] {
  const typed = type?.toLowerCase();
  // hasOwnProperty, not `in`: `in` also matches Object.prototype members, and a
  // type named "constructor" would return that function instead of operators.
  if (
    typed &&
    Object.prototype.hasOwnProperty.call(MetadataTypeOperators, typed)
  ) {
    return MetadataTypeOperators[typed as MetadataValueType];
  }
  return SwitchOperatorOptions.map((x) => x.value);
}

/** Operators that take a set of values rather than a single one. */
export function isMultiValueOperator(op?: string): boolean {
  return op === In || op === NotIn;
}

/**
 * Whether the operator picker can show the operator. A condition saved with an
 * operator outside this set (an API client writing a legacy spelling) has no
 * label to render, so it is normalized instead of being kept.
 */
export function isKnownComparisonOperator(op?: string): boolean {
  return !!op && SwitchOperatorOptions.some((x) => x.value === op);
}

/**
 * The operator that says the same thing on a collection: "=" asks whether the
 * value is present, which a list answers exactly as set membership ("in"), and
 * "≠" asks whether it is absent ("not in"). Membership, not "contains": the
 * backend's "contains" tests part of a stored value, so "red" would match a
 * document whose list holds "redwood". Undefined when the operator has no such
 * counterpart.
 */
export function getEquivalentListOperator(
  op?: string,
): ComparisonOperator | undefined {
  if (op === Equal) {
    return In;
  }
  if (op === NotEqual) {
    return NotIn;
  }
  return undefined;
}

/**
 * Reshapes a condition value for an operator that takes a different shape, so
 * retyping a field never empties a saved condition: a value that is a set stays
 * a set for the set operators, and a single value fills them as a one-element
 * set.
 */
export function reshapeOperatorValue(
  value: unknown,
  op?: string,
): string | string[] {
  const values = Array.isArray(value)
    ? value.map(String)
    : value === undefined || value === null || value === ''
      ? []
      : [String(value)];
  if (isMultiValueOperator(op)) {
    return values;
  }
  return values[0] ?? '';
}
