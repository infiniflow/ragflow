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

import { showsScoredSwitchEscalateHandle } from './scored-switch';

describe('showsScoredSwitchEscalateHandle', () => {
  it('shows the escalate handle by default', () => {
    expect(showsScoredSwitchEscalateHandle(undefined)).toBe(true);
    expect(showsScoredSwitchEscalateHandle(true)).toBe(true);
  });

  it('hides the escalate handle when escalation is off', () => {
    expect(showsScoredSwitchEscalateHandle(false)).toBe(false);
  });

  it('hides choice escalation when the model extracts fields', () => {
    expect(showsScoredSwitchEscalateHandle(true, true)).toBe(false);
  });
});
