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

import { useCallback } from 'react';
import type { UseFormReturn, UseFormSetValue } from 'react-hook-form';
import { ParseType } from '@/constants/knowledge';
import { ParserOptionKind } from './use-parser-options';

// The three parser forms (dataset settings, dataset creation, per-document
// pipeline) all carry this subset of fields. Constraining the handler to it
// guarantees at the call site that the form actually has these fields.
interface ParserFormFields {
  parse_type?: ParseType;
  parser_id?: string;
  pipeline_id?: string;
  pipeline_version_id?: string;
}

// useParserSelectHandler returns a stable onChange handler for
// ParserTreeSelect that maps the resolved (kind, rawId, versionId) triple onto
// the form's parser fields. A version leaf selection writes pipeline_id and
// pipeline_version_id atomically, so a stale version from a previously
// selected pipeline can never survive a switch. Extracting the handler keeps
// the logic in one place and avoids a fresh closure on every render.
export function useParserSelectHandler<T extends ParserFormFields>(
  form: UseFormReturn<T>,
) {
  return useCallback(
    (kind: ParserOptionKind | null, rawId: string, versionId?: string) => {
      // UseFormReturn is invariant in its values type, so the full form cannot
      // be narrowed to ParserFormFields directly. The constraint above
      // guarantees these fields exist; narrowing setValue once keeps the field
      // names and value types below checked.
      const setValue =
        form.setValue as unknown as UseFormSetValue<ParserFormFields>;
      if (kind === ParserOptionKind.BuiltIn) {
        setValue('parse_type', ParseType.BuiltIn);
        setValue('parser_id', rawId);
        setValue('pipeline_id', '');
        setValue('pipeline_version_id', '');
      } else if (kind === ParserOptionKind.Pipeline) {
        setValue('parse_type', ParseType.Pipeline);
        setValue('pipeline_id', rawId);
        setValue('pipeline_version_id', versionId ?? '');
        setValue('parser_id', '');
      } else {
        setValue('parser_id', '');
        setValue('pipeline_id', '');
        setValue('pipeline_version_id', '');
      }
    },
    [form],
  );
}
