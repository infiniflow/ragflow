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
  resolveDecisionModelFormValue,
  resolveDecisionModelSubmitValue,
} from './decision-model-value';

describe('resolveDecisionModelFormValue', () => {
  it('prefers the persisted override over the tenant default', () => {
    expect(resolveDecisionModelFormValue('override', 'default')).toBe(
      'override',
    );
  });

  it('shows the tenant default when the chat has no override', () => {
    expect(resolveDecisionModelFormValue(null, 'default')).toBe('default');
    expect(resolveDecisionModelFormValue(undefined, 'default')).toBe('default');
    expect(resolveDecisionModelFormValue('', 'default')).toBe('default');
  });

  it('stays empty when neither an override nor a default exists', () => {
    expect(resolveDecisionModelFormValue(null, '')).toBeNull();
  });
});

describe('resolveDecisionModelSubmitValue', () => {
  it('maps an empty selection to inherit', () => {
    expect(resolveDecisionModelSubmitValue('', 'default', null)).toBeNull();
    expect(resolveDecisionModelSubmitValue(null, 'default', null)).toBeNull();
    expect(
      resolveDecisionModelSubmitValue(undefined, 'default', 'override'),
    ).toBeNull();
  });

  it('keeps inheriting when an untouched chat shows the tenant default', () => {
    expect(
      resolveDecisionModelSubmitValue('default', 'default', null),
    ).toBeNull();
  });

  it('persists a different selection as an override', () => {
    expect(resolveDecisionModelSubmitValue('other', 'default', null)).toBe(
      'other',
    );
  });

  it('keeps an existing persisted override even when it equals the default', () => {
    expect(
      resolveDecisionModelSubmitValue('default', 'default', 'default'),
    ).toBe('default');
  });
});
