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

// The backend registers the Perplexity tool as `perplexity` with the canvas
// alias `perplexitysearch`; the model-facing name is `perplexity_search`.
export function isPerplexityOperator(value: unknown): boolean {
  return (
    typeof value === 'string' &&
    ['perplexity', 'perplexitysearch'].includes(
      value.trim().replace(/_/g, '').toLowerCase(),
    )
  );
}

// Use agentToolObject precedence; blank names fall through.
export function embeddedToolName(tool: unknown): string | undefined {
  if (!tool || typeof tool !== 'object') {
    return undefined;
  }
  const record = tool as Record<string, unknown>;
  for (const field of ['component_name', 'tool_name', 'name']) {
    const candidate = record[field];
    if (typeof candidate === 'string' && candidate.trim()) {
      return candidate.trim();
    }
  }
  return undefined;
}

// Like subAgentToolObject, only `component_name` marks a sub-Agent; a record
// that says "Agent" in another name field still builds a tool.
export function isSubAgentRecord(tool: unknown): boolean {
  if (!tool || typeof tool !== 'object') {
    return false;
  }
  const { component_name: componentName } = tool as Record<string, unknown>;
  return (
    typeof componentName === 'string' &&
    componentName.trim().toLowerCase() === 'agent'
  );
}
