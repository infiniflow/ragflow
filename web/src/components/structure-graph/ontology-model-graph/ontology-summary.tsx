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

import type { IOntologyGraph } from '@/interfaces/database/document-structure';

import { OntologyStats } from './ontology-stats';
import { OntologyQualityPanel } from './quality-panel';

/**
 * The ontology's page-level summary: its totals next to the compile-quality
 * ledger. Both the dataset compilation view and the document representation
 * view show the same pair, so the composition lives in one place.
 */
export function OntologySummary({ graph }: { graph?: IOntologyGraph }) {
  return (
    <div className="flex shrink-0 flex-col gap-2">
      <OntologyStats graph={graph} />
      {/* The ledger sits next to the totals: the totals say what the scope
          contains, the ledger says what still has to be fixed. */}
      <OntologyQualityPanel graph={graph} />
    </div>
  );
}
