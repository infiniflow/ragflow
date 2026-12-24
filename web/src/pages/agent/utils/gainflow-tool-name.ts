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

// The backend registers the Gainflow tool as `gainflow` with the canvas alias
// `gainflowsearch`; the model-facing name is `gainflow_search`.
export function isGainflowOperator(value: unknown): boolean {
  return (
    typeof value === 'string' &&
    ['gainflow', 'gainflowsearch'].includes(
      value.trim().replace(/_/g, '').toLowerCase(),
    )
  );
}

// BuildByName prefers a registered component over the function name.
export function isGainflowToolRecord(tool: unknown): boolean {
  const componentName = embeddedToolName(tool);
  if (componentName?.toLowerCase() === 'agent') {
    return false;
  }
  if (isGainflowOperator(componentName)) {
    return true;
  }
  if (componentName && goAgentToolNames.has(componentName.toLowerCase())) {
    return false;
  }
  return isGainflowOperator(agentToolFunctionName(tool));
}
