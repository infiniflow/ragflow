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

import { PipelinePreviewResult } from '@/ee/pages/dataflow-result/pipeline-preview-result';
import { useFetchNextChunkList } from '@/hooks/use-chunk-request';
import { useGetDocumentUrl } from '@/components/document-preview/hooks';
import { Routes } from '@/routes';
import {
  useFetchPipelineFileLogDetail,
  useGetPipelineResultSearchParams,
} from './hooks';
import { PipelineResultView } from './view';

function DatasetResult() {
  const { isReadOnly, knowledgeId } = useGetPipelineResultSearchParams();
  const {
    data: { documentInfo },
  } = useFetchNextChunkList();
  const { data } = useFetchPipelineFileLogDetail({});
  const fileUrl = useGetDocumentUrl();
  return (
    <PipelineResultView
      documentInfo={documentInfo}
      dataset={data}
      fileUrl={fileUrl}
      isReadOnly={isReadOnly}
      backTo={
        knowledgeId
          ? `${Routes.DatasetBase}${Routes.DataSetOverview}/${knowledgeId}`
          : '#'
      }
    />
  );
}

export default function DataflowResult() {
  return <PipelinePreviewResult fallback={<DatasetResult />} />;
}
