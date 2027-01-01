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

// Shared Jest mocks for agent form tests. Lives outside __tests__/ so Jest's
// default testMatch does not discover it as a test suite. Import this module
// before importing the form under test.
const mockIdentityTranslate = (key: string) => key;

// The real selector pulls in the app router, which needs browser globals
// jsdom lacks (`Request is not defined`). Query binding is not under test.
jest.mock('./components/query-variable', () => ({
  QueryVariable: () => null,
}));
jest.mock('@/hooks/common-hooks', () => ({
  useTranslate: () => ({ t: mockIdentityTranslate }),
}));
jest.mock('i18next', () => ({
  ...jest.requireActual('i18next'),
  t: mockIdentityTranslate,
}));
jest.mock('react-i18next', () => ({
  ...jest.requireActual('react-i18next'),
  useTranslation: () => ({ t: mockIdentityTranslate }),
}));

export function installResizeObserverStub() {
  global.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as any;
}
