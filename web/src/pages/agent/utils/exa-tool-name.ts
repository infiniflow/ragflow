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

import { embeddedToolName, isSubAgentRecord } from './perplexity-tool-name';
import { agentToolFunctionName, goAgentToolNames } from './tinyfish-tool-name';

export function isExaOperator(value: unknown): boolean {
  return (
    typeof value === 'string' &&
    ['exa', 'exasearch'].includes(value.trim().replace(/_/g, '').toLowerCase())
  );
}

// BuildByName prefers a registered component over the function name.
export function isExaToolRecord(tool: unknown): boolean {
  if (isSubAgentRecord(tool)) {
    return false;
  }
  const componentName = embeddedToolName(tool);
  if (isExaOperator(componentName)) {
    return true;
  }
  if (componentName && goAgentToolNames.has(componentName.toLowerCase())) {
    return false;
  }
  return isExaOperator(agentToolFunctionName(tool));
}
