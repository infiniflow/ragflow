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

export type DocumentIngestOption = {
  delete: boolean;
  apply_kb: boolean;
};

export type DocumentIngestPayload = {
  doc_ids: string[];
  run: number;
  delete?: boolean;
  apply_kb?: boolean;
};

export const buildDocumentIngestPayload = ({
  documentIds,
  run,
  option,
}: {
  documentIds: string[];
  run: number;
  option?: DocumentIngestOption;
}): DocumentIngestPayload => {
  const payload = {
    doc_ids: documentIds,
    run,
    ...(option || {}),
  };

  return run === 1 ? { ...payload, delete: true } : payload;
};
