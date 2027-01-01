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

import fs from 'fs';
import path from 'path';
import { ServerType } from './edit-mcp-form';
import { getMcpServerPreset, McpServerPresets } from './mcp-presets';

it('gives every preset a unique id and form-valid values', () => {
  const ids = McpServerPresets.map((x) => x.id);
  expect(new Set(ids).size).toBe(ids.length);

  for (const preset of McpServerPresets) {
    expect(preset.name).toMatch(/^[a-zA-Z0-9_-]{1,64}$/);
    expect(new URL(preset.url).protocol).toBe('https:');
    expect(Object.values(ServerType)).toContain(preset.server_type);
  }
});

it('points every preset icon at an existing SVG', () => {
  for (const { icon } of McpServerPresets) {
    if (icon) {
      const file = path.join(process.cwd(), 'src/assets/svg', `${icon}.svg`);
      expect(fs.existsSync(file)).toBe(true);
    }
  }
});

it('finds a preset by id', () => {
  expect(getMcpServerPreset('aimlapi')).toMatchObject({
    url: 'https://mcp.aimlapi.com/mcp',
    server_type: ServerType.StreamableHttp,
  });
  expect(getMcpServerPreset('transcriptfetch')).toMatchObject({
    url: 'https://transcriptfetch.com/mcp',
    server_type: ServerType.StreamableHttp,
  });
  expect(getMcpServerPreset('unknown')).toBeUndefined();
});
