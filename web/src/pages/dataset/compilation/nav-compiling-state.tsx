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

import { GenerateStatus } from '@/constants/knowledge';
import { ITraceInfo } from '@/hooks/use-dataset-generate';
import { useTranslation } from 'react-i18next';

import { CompileProgressBoard } from './compile-progress-board';

type NavCompilingStateProps = {
  status: GenerateStatus;
  data?: ITraceInfo;
};

// Full-view placeholder while the Go backend compiles the dataset navigation
// tree and there is no tree content to show yet (the first compile). Once a
// tree exists, incremental compiles surface through the left panel's log
// entry instead of replacing the view.
export function NavCompilingState({ status, data }: NavCompilingStateProps) {
  const { t } = useTranslation();

  return (
    <div className="flex-1 min-h-0 flex flex-col items-center justify-center border border-dashed border-border-button rounded-xl">
      <CompileProgressBoard
        status={status}
        data={data}
        label={t('knowledgeCompilation.navTree')}
      />
    </div>
  );
}
