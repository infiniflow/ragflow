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

import { ParseType } from '@/constants/knowledge';

export enum ParserOptionKind {
  BuiltIn = 'builtin',
  Pipeline = 'pipeline',
}

// buildParserOptionValue packs the parser kind, the raw backend id and (for
// pipelines) the pinned version id into a single select value, e.g.
// "builtin:general" or "pipeline:<pipelineId>:<versionId>". Prefixing avoids
// collisions between short builtin ids (e.g. "general") and 32-char canvas
// pipeline ids, and keeps the value safe to serialize. Pipeline and version
// ids are colon-free hex strings, so splitting on ':' is unambiguous.
export function buildParserOptionValue(
  kind: ParserOptionKind,
  rawId: string,
  versionId?: string,
) {
  return versionId ? `${kind}:${rawId}:${versionId}` : `${kind}:${rawId}`;
}

export function parseParserOptionValue(value?: string): {
  kind: ParserOptionKind;
  rawId: string;
  versionId?: string;
} | null {
  if (!value) return null;
  for (const kind of Object.values(ParserOptionKind)) {
    const prefix = `${kind}:`;
    if (value.startsWith(prefix)) {
      const rest = value.slice(prefix.length);
      if (kind === ParserOptionKind.Pipeline) {
        const separator = rest.indexOf(':');
        if (separator > 0) {
          return {
            kind,
            rawId: rest.slice(0, separator),
            versionId: rest.slice(separator + 1),
          };
        }
      }
      return { kind, rawId: rest };
    }
  }
  return null;
}

// Builtin parser ids saved by older versions, mapped to the id the current
// builtin pipeline catalog uses. The Go backend resolves the same aliases at
// lookup time (internal/ingestion/pipeline/builtin_registry.go); the select
// needs them too, otherwise a saved parser_id like "naive" matches no option
// and renders as unavailable.
const LegacyBuiltinParserAliases: Record<string, string> = {
  naive: 'general',
};

export function resolveBuiltinParserId(rawId: string) {
  return LegacyBuiltinParserAliases[rawId] ?? rawId;
}

// Builtin pipelines come in two families (see the Go registry): parsing
// pipelines parse dataset documents, memory pipelines consume memory messages.
// The catalog lists both because a memory pipeline is a canvas a user can open,
// but a parser picker must offer only the parsing family — the backend rejects a
// memory pipeline as a document's parser_id, since it declares no file family
// and would never parse the file. Entries without a kind predate the field and
// are parsing pipelines.
export function isDocumentParser(item: { kind?: string }) {
  return item.kind !== 'memory';
}

// builtinParserOptions maps the builtin pipeline catalog onto parser-picker
// options, dropping the memory family. The catalog is shared with the builtin
// pipeline list UI, which shows both families.
export function builtinParserOptions(
  canvas: Array<{ id: string; title: string; kind?: string }> = [],
): Array<{ label: string; value: string }> {
  return canvas
    .filter(isDocumentParser)
    .map((item) => ({ label: item.title, value: item.id }));
}

// buildParserSelectValue derives the ParserTreeSelect value from the form's
// parse_type / parser_id / pipeline_id / pipeline_version_id fields. Builtin
// ids pass through the legacy alias map so old saved values keep matching an
// option. A pipeline without a concrete version (an unpinned binding whose
// version list has not resolved yet) yields no value, so the select shows its
// placeholder until the latest-version prefill fills the field in. An empty id
// likewise yields undefined instead of a dangling "kind:" value.
export function buildParserSelectValue({
  parseType,
  parserId,
  pipelineId,
  pipelineVersionId,
}: {
  parseType?: ParseType;
  parserId?: string;
  pipelineId?: string;
  pipelineVersionId?: string;
}): string | undefined {
  if (parseType === ParseType.BuiltIn) {
    return parserId
      ? buildParserOptionValue(
          ParserOptionKind.BuiltIn,
          resolveBuiltinParserId(parserId),
        )
      : undefined;
  }
  return pipelineId && pipelineVersionId
    ? buildParserOptionValue(
        ParserOptionKind.Pipeline,
        pipelineId,
        pipelineVersionId,
      )
    : undefined;
}
