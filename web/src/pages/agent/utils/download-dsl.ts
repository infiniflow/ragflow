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

import { DSL } from '@/interfaces/database/agent';
import { downloadJsonFile } from '@/utils/file-util';
import { clearSensitiveFields } from './clear-sensitive-fields';

/**
 * Shared agent-DSL download path: strips sensitive credentials
 * and writes the canonical wire shape to `<title>.json`. Used by the
 * canvas export button and the version-history page so both emit
 * the same structure.
 */
export const downloadDsl = (dsl: DSL | Record<string, any>, title: string) => {
  const sanitizedDsl = clearSensitiveFields(dsl);
  downloadJsonFile(
    { ...sanitizedDsl, globals: { ...(sanitizedDsl.globals ?? {}) } },
    `${title}.json`,
  );
};
