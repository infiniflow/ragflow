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

import { Button } from '@/components/ui/button';
import message from '@/components/ui/message';
import { fetchSoMarkUsage } from '@/services/somark-service';
import { ChartColumn } from 'lucide-react';
import { FC, useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';

/** What the balance route returns for a SoMark instance. */
interface SoMarkUsage {
  remaining_paid_pages: number;
  remaining_free_pages_today: number;
  remaining_free_pages_this_month: number;
  usage?: {
    total_pages: number;
    projects: {
      /** Null for the pages of deleted projects, which come as one entry. */
      project_id: string | null;
      project_name: string | null;
      total_pages: number;
    }[];
  };
}

interface SoMarkUsageQueryProps {
  providerName: string;
  instanceName: string;
}

/** The code of an ended RAGFlow session: the page goes to the login by itself. */
const Unauthenticated = 401;

/** Remaining pages of the SoMark account and the pages each project used, asked for on demand. */
export const SoMarkUsageQuery: FC<SoMarkUsageQueryProps> = ({
  providerName,
  instanceName,
}) => {
  const { t } = useTranslation('translation', { keyPrefix: 'setting.somark' });
  const [loading, setLoading] = useState(false);
  const [result, setResult] = useState<SoMarkUsage | null>(null);

  const query = useCallback(async () => {
    setLoading(true);
    setResult(null);
    try {
      const { data } = await fetchSoMarkUsage(providerName, instanceName);
      if (data.code === 0) {
        setResult(data.data);
      } else if (data.code !== Unauthenticated) {
        message.error(data.message || t('usageFailed'));
      }
    } catch {
      message.error(t('usageFailed'));
    } finally {
      setLoading(false);
    }
  }, [instanceName, providerName, t]);

  return (
    <div className="flex flex-col gap-3">
      <Button
        type="button"
        variant="outline"
        className="self-start"
        loading={loading}
        onClick={query}
      >
        {!loading && <ChartColumn size={14} />}
        {t('usageQuery')}
      </Button>
      {result && (
        <dl
          className="grid grid-cols-[1fr_auto] gap-x-4 gap-y-1 rounded-lg border border-border-button bg-bg-input px-3 py-2 text-sm text-text-primary"
          data-testid="somark-usage"
        >
          <dt>{t('usagePaid')}</dt>
          <dd>{result.remaining_paid_pages.toLocaleString()}</dd>
          <dt>{t('usageFreeToday')}</dt>
          <dd>{result.remaining_free_pages_today.toLocaleString()}</dd>
          <dt>{t('usageFreeMonth')}</dt>
          <dd>{result.remaining_free_pages_this_month.toLocaleString()}</dd>
          {result.usage && (
            <>
              <dt>{t('usageUsed')}</dt>
              <dd>{result.usage.total_pages.toLocaleString()}</dd>
              {result.usage.projects.map((project) => (
                <div
                  key={project.project_id ?? ''}
                  className="col-span-2 grid grid-cols-subgrid pl-3 text-xs text-text-secondary"
                >
                  <dt className="min-w-0 break-words">
                    {project.project_name || t('usageOther')}
                  </dt>
                  <dd>{project.total_pages.toLocaleString()}</dd>
                </div>
              ))}
            </>
          )}
        </dl>
      )}
    </div>
  );
};
