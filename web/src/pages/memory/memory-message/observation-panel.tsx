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
import { formatDate } from '@/utils/date';
import { t } from 'i18next';
import {
  IMemoryConsolidation,
  IMemoryObservation,
  MemoryConsolidationStatus,
} from './interface';

interface ObservationPanelProps {
  observations?: IMemoryObservation[];
  consolidation?: IMemoryConsolidation;
  canWrite: boolean;
  consolidating: boolean;
  resetting?: boolean;
  onConsolidate: () => void;
  onRetryFailed?: () => void;
}

const statusClassNames: Record<MemoryConsolidationStatus, string> = {
  idle: 'bg-state-success-5 text-state-success',
  pending: 'bg-state-warning-5 text-state-warning',
  running: 'bg-state-warning-5 text-state-warning',
  // waiting: parked because extraction still owns rows — work is queued, not done.
  waiting: 'bg-state-warning-5 text-state-warning',
  // exhausted: the pass gave up after repeated failures and needs the action,
  // not another poll; showing it as idle would hide the only state that needs a person.
  exhausted: 'bg-state-error-5 text-state-error',
  failed: 'bg-state-error-5 text-state-error',
};

const statusLabel = (status: MemoryConsolidationStatus) => {
  switch (status) {
    case 'pending':
      return t('memory.messages.consolidationPending');
    case 'running':
      return t('memory.messages.consolidationRunning');
    case 'waiting':
      return t('memory.messages.consolidationWaiting');
    case 'exhausted':
      return t('memory.messages.consolidationExhausted');
    case 'failed':
      return t('memory.messages.consolidationFailed');
    default:
      return t('memory.messages.consolidationIdle');
  }
};

export function ObservationPanel({
  observations = [],
  consolidation,
  canWrite,
  consolidating,
  resetting = false,
  onConsolidate,
  onRetryFailed,
}: ObservationPanelProps) {
  const status: MemoryConsolidationStatus = consolidation?.status ?? 'idle';

  return (
    <section className="mb-4 rounded-lg border border-border-default bg-bg-base p-4">
      <header className="flex flex-wrap items-start justify-between gap-2">
        <div>
          <div className="flex items-center gap-2">
            <h3 className="text-base font-medium">
              {t('memory.messages.observations')}
            </h3>
            <span
              className={`rounded-full px-2 py-0.5 text-xs ${statusClassNames[status]}`}
            >
              {statusLabel(status)}
            </span>
          </div>
          <p className="pt-1 text-sm text-text-secondary">
            {t('memory.messages.observationsDescription')}
          </p>
        </div>
        {canWrite && (
          <div className="flex items-center gap-2">
            {!!consolidation?.failed_rows && onRetryFailed && (
              <Button
                variant="outline"
                size="sm"
                disabled={resetting || consolidating}
                onClick={onRetryFailed}
              >
                {t('memory.messages.retryFailedRows')}
              </Button>
            )}
            <Button
              variant="outline"
              size="sm"
              disabled={consolidating || status === 'running'}
              onClick={onConsolidate}
            >
              {t('memory.messages.consolidateNow')}
            </Button>
          </div>
        )}
      </header>

      <dl className="mt-3 flex flex-wrap gap-x-6 gap-y-1 text-sm">
        <div className="flex gap-1">
          <dt className="text-text-secondary">
            {t('memory.messages.consolidatedAt')}
          </dt>
          <dd>
            {consolidation?.consolidated_at_time != null
              ? formatDate(consolidation.consolidated_at_time)
              : (consolidation?.consolidated_at ??
                t('memory.messages.neverConsolidated'))}
          </dd>
        </div>
        {!!consolidation?.attempt_count && (
          <div className="flex gap-1">
            <dt className="text-text-secondary">
              {t('memory.messages.consolidationAttempts')}
            </dt>
            <dd>{consolidation.attempt_count}</dd>
          </div>
        )}
        {consolidation?.last_error && (
          <div className="flex min-w-0 gap-1">
            <dt className="text-text-secondary">
              {t('memory.messages.consolidationError')}
            </dt>
            <dd className="truncate text-text-danger">
              {consolidation.last_error}
            </dd>
          </div>
        )}
      </dl>

      {observations.length === 0 ? (
        <p className="mt-3 text-sm text-text-secondary">
          {t('memory.messages.noObservations')}
        </p>
      ) : (
        <ul className="mt-3 max-h-72 space-y-2 overflow-y-auto pr-1">
          {observations.map((observation) => (
            <li
              key={observation.id}
              className="rounded-md border border-border-default px-3 py-2"
            >
              <p className="text-sm whitespace-pre-wrap">
                {observation.content}
              </p>
              <div className="mt-1 flex flex-wrap gap-x-4 gap-y-1 text-xs text-text-secondary">
                <span>{observation.observation_key}</span>
                {observation.merge_group && (
                  <span>{observation.merge_group}</span>
                )}
                <span>
                  {t('memory.messages.observationSources', {
                    count: observation.source_count,
                  })}
                </span>
                <span>
                  {observation.consolidated_at_time != null
                    ? formatDate(observation.consolidated_at_time)
                    : observation.consolidated_at}
                </span>
              </div>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
