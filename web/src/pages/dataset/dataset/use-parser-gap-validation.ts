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

import type { IDocumentInfo } from '@/interfaces/database/document';
import { useCallback } from 'react';
import { useKnowledgeBaseContext } from '../contexts/knowledge-base-context';
import {
  attachAutoSwitchTargets,
  FileParserGap,
  findDocumentsParserGaps,
  findFilesParserGaps,
  getSavedParserConfig,
  type UploadFileParserGap,
} from './utils';

/**
 * Validates that each file can be parsed under the Parser operator config it
 * actually runs with: the file type must be declared in the operator setups,
 * and audio/video additionally need their model configured.
 */
export function useParserGapValidation() {
  const { knowledgeBase, loading } = useKnowledgeBaseContext();

  // Skip while the dataset is loading: its parser_config is not readable
  // yet and every file would look unsupported. A missing Parser entry means
  // the config predates operator-scoped settings, so type support cannot be
  // determined either.
  //
  // Upload runs before the backend parser switch, so each gap is annotated
  // with the fate the backend will give the file (see
  // attachAutoSwitchTargets).
  const findParseGaps = useCallback(
    (names: string[]): UploadFileParserGap[] => {
      if (loading) {
        return [];
      }
      const config = getSavedParserConfig(knowledgeBase);
      if (!config) {
        return [];
      }
      return attachAutoSwitchTargets(findFilesParserGaps(names, config));
    },
    [loading, knowledgeBase],
  );

  // Parse-time validation: a document may override the dataset parser, and
  // its row carries the config it actually runs with — validate against that,
  // falling back to the dataset-level config for rows without one.
  const findDocumentParseGaps = useCallback(
    (
      documents: Pick<IDocumentInfo, 'name' | 'parser_config'>[],
    ): FileParserGap[] => {
      if (loading) {
        return [];
      }
      return findDocumentsParserGaps(
        documents,
        getSavedParserConfig(knowledgeBase),
      );
    },
    [loading, knowledgeBase],
  );

  return { findParseGaps, findDocumentParseGaps };
}
