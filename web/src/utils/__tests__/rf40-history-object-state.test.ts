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
describe('object destination state', () => {
  afterEach(() => window.history.replaceState(null, '', '/'));
  test.each(['push', 'replace'] as const)(
    '%s preserves destination state',
    (method) => {
      history[method]({
        pathname: '/session',
        search: '?view=chat',
        hash: '#answer',
        state: { from: 'object' },
      });
      expect(history.location).toEqual({
        pathname: '/session',
        search: '?view=chat',
        hash: '#answer',
        state: { from: 'object' },
      });
    },
  );
  test.each(['push', 'replace'] as const)(
    '%s preserves explicit state precedence',
    (method) => {
      history[method](
        { pathname: '/session', state: { from: 'object' } },
        { from: 'argument' },
      );
      expect(history.location.state).toEqual({ from: 'argument' });
    },
  );
  test.each(['push', 'replace'] as const)(
    '%s honors explicit null state',
    (method) => {
      history[method](
        { pathname: '/session', state: { from: 'object' } },
        null,
      );
      expect(history.location.state).toBeNull();
    },
  );
  test('preserves string destination state', () => {
    history.push('/next', { from: 'string' });
    expect(history.location.state).toEqual({ from: 'string' });
  });
});
