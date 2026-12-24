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

import { TruncatedText } from '@/components/truncated-text';
import { Button } from '@/components/ui/button';
import { BeginQuery } from '@/pages/agent/interface';
import { SlidersHorizontal } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { formatBeginParameterValue } from '../utils/format-begin-parameter';

interface SessionParameterBarProps {
  beginInputs: BeginQuery[];
  // The inputs submitted for the displayed session; read-only once set.
  params: BeginQuery[];
  missing: boolean;
  onFill(): void;
}

export function SessionParameterBar({
  beginInputs,
  params,
  missing,
  onFill,
}: SessionParameterBarProps) {
  const { t } = useTranslation();

  if (missing) {
    const hint = t('explore.beginParametersRequired', {
      count: beginInputs.length,
    });

    return (
      <div
        className="mb-2 flex items-center gap-2 rounded-xl border border-border-button px-3 py-2 text-sm text-text-secondary"
        data-testid="agent-explore-begin-parameters-missing"
      >
        <SlidersHorizontal className="size-4 shrink-0" />
        <TruncatedText
          as="span"
          className="min-w-0 flex-1 truncate"
          tooltip={hint}
        >
          {hint}
        </TruncatedText>
        <Button
          variant="secondary"
          size="sm"
          className="shrink-0"
          onClick={onFill}
        >
          {t('explore.fillBeginParameters')}
        </Button>
      </div>
    );
  }

  return (
    <div
      className="mb-2 flex items-center gap-2 overflow-x-auto text-sm text-text-secondary"
      data-testid="agent-explore-begin-parameters"
    >
      <span className="shrink-0">{t('explore.beginParameters')}</span>
      {params.map((param) => {
        const summary = `${param.name || param.key}: ${formatBeginParameterValue(param)}`;

        return (
          <TruncatedText
            key={param.key}
            as="span"
            className="max-w-64 shrink-0 truncate rounded-md bg-bg-card px-2 py-1 text-text-primary"
            tooltip={summary}
          >
            {summary}
          </TruncatedText>
        );
      })}
    </div>
  );
}
