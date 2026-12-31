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

import { Operator } from '@/constants/agent';
import { isAutomatioOperator } from './automatio-tool-name';
import { isExaOperator } from './exa-tool-name';
import { isGainflowOperator } from './gainflow-tool-name';
import { isScrapeDoOperator } from './scrapedo-tool-name';
import { isSerpWizOperator } from './serpwiz-tool-name';
import { isTinyFishOperator } from './tinyfish-tool-name';

// The backend registers the Octen tool as `octen` with the canvas alias
// `octensearch`; the model-facing name is `octen_search`.
export function isOctenOperator(value: unknown): boolean {
  return (
    typeof value === 'string' &&
    ['octen', 'octensearch'].includes(
      value.trim().replace(/_/g, '').toLowerCase(),
    )
  );
}

// The backend registers the tool as `skip_the_rest` with the canvas alias
// `skiptherest`.
export function isSkipTheRestOperator(value: unknown): boolean {
  return (
    typeof value === 'string' &&
    value.trim().replace(/_/g, '').toLowerCase() === 'skiptherest'
  );
}

// Imported DSLs may spell the Octen tool `octen` or `octen_search` (and the
// TinyFish tool `tinyfish` or `tinyfish_search`); map them to the operator so
// the editor opens the matching settings form.
export function toolFormComponentName(name: string | undefined) {
  if (isAutomatioOperator(name)) {
    return Operator.AutomatioSearch;
  }
  if (isExaOperator(name)) {
    return Operator.ExaSearch;
  }
  if (isGainflowOperator(name)) {
    return Operator.GainflowSearch;
  }
  if (isSerpWizOperator(name)) {
    return Operator.SerpWizSearch;
  }
  if (isOctenOperator(name)) {
    return Operator.OctenSearch;
  }
  if (isScrapeDoOperator(name)) {
    return Operator.ScrapeDoExtract;
  }
  if (isSkipTheRestOperator(name)) {
    return Operator.SkipTheRest;
  }
  return isTinyFishOperator(name) ? Operator.TinyFishSearch : name;
}
