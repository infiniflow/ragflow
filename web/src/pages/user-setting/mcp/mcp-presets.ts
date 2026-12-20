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

import { ServerType } from './edit-mcp-form';

export interface McpServerPreset {
  // Stable key used as the select value.
  id: string;
  // Shown in the preset select.
  label: string;
  // Prefilled form values. `name` must satisfy the form's name rule.
  name: string;
  url: string;
  server_type: ServerType;
  // Where the user gets the token for the Authorization Token field.
  apiKeyUrl?: string;
  // SVG under src/assets/svg, without the extension.
  icon?: string;
}

// Well-known remote MCP servers offered as a quick start in the add dialog.
// The user still enters their own token; presets never carry credentials.
export const McpServerPresets: McpServerPreset[] = [
  {
    id: 'aimlapi',
    label: 'AI/ML API',
    name: 'aimlapi',
    url: 'https://mcp.aimlapi.com/mcp',
    server_type: ServerType.StreamableHttp,
    apiKeyUrl: 'https://aimlapi.com/app/keys',
    icon: 'llm/aimlapi',
  },
  {
    id: 'transcriptfetch',
    label: 'TranscriptFetch',
    name: 'transcriptfetch',
    url: 'https://transcriptfetch.com/mcp',
    server_type: ServerType.StreamableHttp,
    apiKeyUrl: 'https://transcriptfetch.com/app/keys',
    icon: 'mcp/transcriptfetch',
  },
];

export function getMcpServerPreset(id: string) {
  return McpServerPresets.find((x) => x.id === id);
}
