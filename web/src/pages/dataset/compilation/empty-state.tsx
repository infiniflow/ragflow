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

import { EmptyStateTitleKeyMap } from '@/ee/pages/dataset/compilation/constants';
import { useTranslation } from 'react-i18next';

import { buttonVariants } from '@/components/ui/button';
import { ITraceInfo, useGenerateStatus } from '@/hooks/use-dataset-generate';

import { GenerableViewMode, ViewMode, ViewModeLabelKeyMap } from './constants';
import { CompileProgressBoard } from './compile-progress-board';

type EmptyStateType = GenerableViewMode;

interface ICompilationEmptyStateProps {
  type: EmptyStateType;
  data?: ITraceInfo;
}

const TitleKeyMap: Record<EmptyStateType, string> = {
  [ViewMode.LlmWiki]: 'knowledgeCompilation.noWikiPages',
  [ViewMode.Skills]: 'knowledgeCompilation.noSkills',
  [ViewMode.Graph]: 'knowledgeCompilation.noStructureGraph',
  [ViewMode.MindMap]: 'knowledgeCompilation.noStructureMindmap',
  ...EmptyStateTitleKeyMap,
};

export function CompilationEmptyState({
  type,
  data,
}: ICompilationEmptyStateProps) {
  const { t } = useTranslation();
  const { status } = useGenerateStatus(data);

  const showProgress = status === 'running' || status === 'failed';

  return (
    <div className="flex-1 min-h-0 flex flex-col items-center justify-center">
      {!showProgress ? (
        <div className="flex w-full max-w-xl flex-col items-center gap-4 p-6 text-center break-words">
          <p className="text-text-secondary text-lg">{t(TitleKeyMap[type])}</p>
          <p className="text-sm text-text-secondary">
            {t('knowledgeCompilation.compilationPipelineRequired')}
          </p>
          {type === ViewMode.LlmWiki && (
            <p className="text-sm text-text-secondary">
              {t('knowledgeCompilation.wikiTemplateRequired')}
            </p>
          )}
          <a
            className={buttonVariants({ variant: 'link' })}
            href="https://ragflow.io/docs/knowledge_compilation/apply_knowledge_compilation_template"
            target="_blank"
            rel="noopener noreferrer"
          >
            {t('knowledgeCompilation.compilationGuide')}
          </a>
        </div>
      ) : (
        <CompileProgressBoard
          status={status}
          data={data}
          label={t(ViewModeLabelKeyMap[type])}
        />
      )}
    </div>
  );
}

export default CompilationEmptyState;
