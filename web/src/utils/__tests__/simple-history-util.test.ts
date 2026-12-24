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

import { history } from '../simple-history-util';

describe('simple-history-util history.location', () => {
  afterEach(() => {
    window.history.replaceState(null, '', '/');
  });

  it('exposes the current path segments from window.location', () => {
    window.history.replaceState(null, '', '/foo?bar=1#baz');

    expect(history.location.pathname).toBe('/foo');
    expect(history.location.search).toBe('?bar=1');
    expect(history.location.hash).toBe('#baz');
  });

  it('reflects the real browser navigation state after replace()', () => {
    const state = { token: 'abc' };
    history.replace('/session', state);

    expect(window.history.state).toEqual(state);
    // Regression: the getter previously read the GlobalHistory instance's
    // own (never-assigned) `state` field instead of window.history.state,
    // so it always returned undefined.
    expect(history.location.state).toEqual(state);
  });

  it('reflects the real browser navigation state after push()', () => {
    const state = { from: '/prev' };
    history.push('/next', state);

    expect(history.location.state).toEqual(state);
    expect(history.location.state).toEqual(window.history.state);
  });
});
