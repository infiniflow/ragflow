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

import { parseDelimiterListForDisplay } from '@/utils/delimiter-preview';
import isEmpty from 'lodash/isEmpty';
import omit from 'lodash/omit';
import { TitleChunkerMethod } from '../constant';
import { TitleChunkerFormSchemaType } from '../form/title-chunker-form';
import { TokenChunkerFormSchemaType } from '../form/token-chunker-form';

// Because the array of react-hook-form must be object data,
// it needs to be converted into a simple data type array required by the backend
function transformObjectArrayToPureArray(
  list: Array<Record<string, any>>,
  field: string,
) {
  return Array.isArray(list)
    ? list.filter((x) => !isEmpty(x[field])).map((y) => y[field])
    : [];
}

// Decides whether an empty delimiter list should be re-seeded with the
// default '\n' row. Only legacy nodes need it: nodes saved under the removed
// 'token_size' tab always persisted an empty list (older DSLs may not even
// carry a mode). Nodes written by the current form have an explicit
// 'delimiter'/'one' mode, so an empty list there is a deliberate choice —
// pure token-size chunking, which both backends support — and must survive.
export function shouldSeedDefaultDelimiter(
  delimiterMode: string | undefined,
  delimiters: unknown,
): boolean {
  return (
    isEmpty(delimiters) &&
    delimiterMode !== 'delimiter' &&
    delimiterMode !== 'one'
  );
}

// Migrates legacy token chunker values to the current form shape. Idempotent,
// so every boundary (form defaults, canvas save, dataset load) can apply it:
// - 'token_size' (removed tab) or an absent mode falls back to 'delimiter';
// - only legacy nodes get the empty delimiter list re-seeded (the general
//   chunker never had the legacy tab, so callers pass seedLegacyDelimiter:
//   false — an empty list there is always a deliberate choice);
// - enable_children predates the toggle: derive it from the children list.
export function normalizeTokenChunkerFormValues<T extends Record<string, any>>(
  values: T,
  { seedLegacyDelimiter = true } = {},
) {
  return {
    ...values,
    delimiter_mode: values.delimiter_mode === 'one' ? 'one' : 'delimiter',
    delimiters:
      seedLegacyDelimiter &&
      shouldSeedDefaultDelimiter(values.delimiter_mode, values.delimiters)
        ? [{ value: '\n' }]
        : (values.delimiters ?? []),
    enable_children:
      values.enable_children ??
      (Array.isArray(values.children_delimiters) &&
        values.children_delimiters.length > 0),
    children_delimiters: values.children_delimiters ?? [],
  };
}

export function transformTokenChunkerParams(
  params: TokenChunkerFormSchemaType,
  { seedLegacyDelimiter = true } = {},
) {
  const { image_table_context_window, ...rest } =
    normalizeTokenChunkerFormValues(params, { seedLegacyDelimiter });
  const imageTableContextWindow = Number(image_table_context_window || 0);
  return {
    ...rest,
    // Keep the configured values in 'one' mode too: the chunker ignores them
    // while merging everything into a single chunk, but zeroing them here
    // wiped the user's settings on every save (they reloaded as 0 / ["\n"]).
    overlapped_percent: Number(rest.overlapped_percent) / 100,
    delimiters: rest.delimiters.map(
      ({ value }: { value?: string }) => value ?? '',
    ),
    table_context_size: imageTableContextWindow,
    image_context_size: imageTableContextWindow,

    // Unset children delimiters if this option is not enabled
    children_delimiters: rest.enable_children
      ? rest.children_delimiters.map(
          ({ value }: { value?: string }) => value ?? '',
        )
      : [],
  };
}

// The Go chunker treats a bare entry as a soft split point (the split pieces
// are still merged up to the chunk token size). The shared chunker form shows
// the matching tip.
export function getChunkerDelimiterTipKey() {
  return 'flow.delimitersTip';
}

export function getChunkerDelimiterPreview(values: (string | undefined)[]) {
  return parseDelimiterListForDisplay(values, { keepBare: true });
}

// The child split activates every non-empty entry on both backends, so the
// child preview never drops bare rows.
export function getChunkerChildrenDelimiterPreview(
  values: (string | undefined)[],
) {
  return parseDelimiterListForDisplay(values, { keepBare: true });
}

export function transformGeneralChunkerParams(
  params: TokenChunkerFormSchemaType,
) {
  // The general chunker never had the legacy 'token_size' tab, so an empty
  // delimiter list is always a deliberate choice — skip the legacy re-seed.
  const result = omit(
    transformTokenChunkerParams(params, { seedLegacyDelimiter: false }),
    ['delimiter_mode'],
  );
  result.table_context_size = Number(params.table_context_size || 0);
  result.image_context_size = Number(params.image_context_size || 0);
  return result;
}

// Resolve active heading settings and preserve independent media-context budgets.
export function transformTitleChunkerParams(
  params: TitleChunkerFormSchemaType,
) {
  const activeRules =
    (params.method === TitleChunkerMethod.Group
      ? params.groupRules
      : params.hierarchyRules) ?? params.rules;

  const levels = (activeRules || []).map((rule) =>
    transformObjectArrayToPureArray(rule.levels, 'expression'),
  );

  const hierarchyValue =
    (params.method === TitleChunkerMethod.Group
      ? params.hierarchyGroup
      : params.hierarchyHierarchy) ?? params.hierarchy;

  // The token cap is split per method like rules/hierarchy above; the runtime
  // components read the shared chunk_token_cap, so resolve the active
  // method's value into it. Snapshots stored before the split carry only the
  // shared key — fall back to it. When no cap key exists at all (the manual
  // chunker strips them), write none.
  const chunkTokenCap =
    (params.method === TitleChunkerMethod.Group
      ? params.groupChunkTokenCap
      : params.hierarchyChunkTokenCap) ?? params.chunk_token_cap;

  // Persist each method's rules, hierarchy value and token cap under its own
  // key so the stored config keeps them independent (the shared
  // `levels`/`hierarchy`/`chunk_token_cap` keys carry only the active
  // method's values for the backend components). The load side
  // (`transformTitleChunkerConfigToForm` and `transformApiResponseToForm`)
  // reads these split keys first and only falls back to migrating the shared
  // keys when they are absent.
  return {
    ...omit(params, [
      // Legacy pre-split rules field. The active rules have already been
      // resolved (with `rules` as fallback) into `levels` above.
      'rules',
    ]),
    method: params.method,
    hierarchy: Number(hierarchyValue || 0),
    include_heading_content: Boolean(params.include_heading_content),
    root_chunk_as_heading: Boolean(params.root_chunk_as_heading),
    table_context_size: Number(params.table_context_size ?? 0),
    image_context_size: Number(params.image_context_size ?? 0),
    ...(chunkTokenCap === undefined || chunkTokenCap === null
      ? {}
      : { chunk_token_cap: Number(chunkTokenCap) }),
    levels,
  };
}
