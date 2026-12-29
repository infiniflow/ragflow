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

import { embeddedToolName } from './perplexity-tool-name';
import { agentToolFunctionName, goAgentToolNames } from './tinyfish-tool-name';

// The backend registers the OneCLI tool as `onecli` with the canvas alias
// `oneclirequest`; the model-facing name is `onecli_request`.
export function isOneCLIOperator(value: unknown): boolean {
  return (
    typeof value === 'string' &&
    ['onecli', 'oneclirequest'].includes(
      value.trim().replace(/_/g, '').toLowerCase(),
    )
  );
}

// Mirrors agentToolObject + BuildByName, like isTinyFishToolRecord: the
// component name decides when it names OneCLI or another tool the Go registry
// builds; any other component name falls back to the function name.
export function isOneCLIToolRecord(tool: unknown): boolean {
  const componentName = embeddedToolName(tool);
  if (isOneCLIOperator(componentName)) {
    return true;
  }
  if (componentName && goAgentToolNames.has(componentName.toLowerCase())) {
    return false;
  }
  return isOneCLIOperator(agentToolFunctionName(tool));
}
