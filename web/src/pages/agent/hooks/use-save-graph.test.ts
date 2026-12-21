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

import { shouldAutosaveCanvas } from './use-save-graph';

describe('shouldAutosaveCanvas', () => {
  const ready = {
    chatDrawerVisible: false,
    agentId: 'agent-1',
    agentLoaded: true,
    nodeCount: 2,
    edgeCount: 1,
  };

  it('autosaves a loaded canvas with nodes', () => {
    expect(shouldAutosaveCanvas(ready)).toBe(true);
  });

  it('skips while the chat drawer is open', () => {
    expect(shouldAutosaveCanvas({ ...ready, chatDrawerVisible: true })).toBe(
      false,
    );
  });

  it('skips before the agent id is on the route', () => {
    expect(shouldAutosaveCanvas({ ...ready, agentId: undefined })).toBe(false);
  });

  it('skips before the agent detail has loaded', () => {
    expect(shouldAutosaveCanvas({ ...ready, agentLoaded: false })).toBe(false);
  });

  it('skips an empty nodes/edges store so autosave cannot wipe a pipeline', () => {
    expect(shouldAutosaveCanvas({ ...ready, nodeCount: 0, edgeCount: 0 })).toBe(
      false,
    );
  });

  it('still autosaves when there are nodes but no edges', () => {
    expect(shouldAutosaveCanvas({ ...ready, edgeCount: 0 })).toBe(true);
  });
});
