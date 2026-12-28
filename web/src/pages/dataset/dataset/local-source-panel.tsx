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

import { ConfirmDeleteDialog } from '@/components/confirm-delete-dialog';
import message from '@/components/ui/message';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Progress } from '@/components/ui/progress';
import { formatFileSize } from '@/utils/common-util';
import { useDatasetEditButtonDisabled } from '@/ee/hooks/logic-hooks/use-permission';
import {
  LocalSourceInfo,
  LocalSourceProgress,
  LocalSourceKeys,
  rebuildLocalFolderSource,
  removeLocalFolderSource,
  scanLocalFolderSource,
  updateLocalFolderSource,
  useCapabilities,
  useLocalFolderSource,
  useLocalFolderSourcePreview,
} from '@/hooks/use-local-source';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { FolderSync, Loader2 } from 'lucide-react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useKnowledgeBaseContext } from '../contexts/knowledge-base-context';

function formatEtaDuration(seconds: number): string {
  const total = Math.max(0, Math.round(seconds));
  if (total < 60) return `${total}s`;
  const m = Math.floor(total / 60);
  const s = total % 60;
  return s > 0 ? `${m}m ${s}s` : `${m}m`;
}

function EtaLabel({ progress }: { progress: LocalSourceProgress }) {
  const { t } = useTranslation();
  switch (progress.eta_status) {
    case 'done':
      return <span>{t('knowledgeList.localSource.etaDone')}</span>;
    case 'stalled':
      return <span>{t('knowledgeList.localSource.etaStalled')}</span>;
    case 'rough':
      return (
        <span>
          {t('knowledgeList.localSource.etaRough', {
            time: formatEtaDuration(progress.eta_seconds),
          })}
        </span>
      );
    case 'good':
      return (
        <span>
          {t('knowledgeList.localSource.etaGood', {
            time: formatEtaDuration(progress.eta_seconds),
          })}
        </span>
      );
    default:
      return <span>{t('knowledgeList.localSource.etaEstimating')}</span>;
  }
}

export function LocalSourcePanel() {
  const { capabilities } = useCapabilities();
  if (!capabilities.local_file_source) return null;
  return <LocalSourcePanelConnected />;
}

function LocalSourcePanelConnected() {
  const { knowledgeBase } = useKnowledgeBaseContext();
  return knowledgeBase?.id ? (
    <LocalSourcePanelView datasetId={knowledgeBase.id} />
  ) : null;
}

function LocalSourcePanelView({ datasetId }: { datasetId: string }) {
  const { data: source } = useLocalFolderSource(datasetId);
  if (!source) return null;
  return (
    <LocalSourcePanelBody
      key={`${source.connector_id}:${source.root}`}
      source={source}
      datasetId={datasetId}
    />
  );
}

type RulesRequestBody = {
  ignore?: string[];
  scan_interval_minutes?: number;
  confirm_remove?: boolean;
};

interface PanelBodyProps {
  source: LocalSourceInfo;
  datasetId: string;
}

function LocalSourcePanelBody({ source, datasetId }: PanelBodyProps) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const datasetEditButtonDisabled = useDatasetEditButtonDisabled();

  const [editing, setEditing] = useState(false);
  const [ignoreInput, setIgnoreInput] = useState(
    (source.ignore ?? []).join(', '),
  );
  const [intervalInput, setIntervalInput] = useState(
    String(source.scan_interval_minutes || 5),
  );
  const [rebuildPath, setRebuildPath] = useState(source.root || '');
  const [shrinkPrompt, setShrinkPrompt] = useState<{
    body: RulesRequestBody;
    removed: number;
    total: number;
    examples: string[];
  } | null>(null);

  const invalidate = () =>
    queryClient.invalidateQueries({
      queryKey: LocalSourceKeys.detail(datasetId),
    });

  const scanMutation = useMutation({
    mutationFn: () => scanLocalFolderSource(datasetId),
    onSuccess: async () => {
      message.success(t('knowledgeList.localSource.scanTriggered'));
      await invalidate();
    },
    onError: (err: any) => message.error(err?.info?.message || err?.message),
  });

  const rebuildMutation = useMutation({
    mutationFn: (path?: string) => rebuildLocalFolderSource(datasetId, path),
    onSuccess: async () => {
      message.success(t('knowledgeList.localSource.rebuildTriggered'));
      await invalidate();
    },
    onError: (err: any) => message.error(err?.info?.message || err?.message),
  });

  const updateMutation = useMutation({
    mutationFn: (body: RulesRequestBody) =>
      updateLocalFolderSource(datasetId, body),
    onSuccess: async () => {
      setEditing(false);
      setShrinkPrompt(null);
      await invalidate();
    },
    onError: (err: any, variables: RulesRequestBody) => {
      const data = err?.info?.data;
      if (data?.confirm_required) {
        // Snapshot the exact request body that triggered this warning.
        setShrinkPrompt({
          body: {
            ignore: variables.ignore ?? [],
            scan_interval_minutes: variables.scan_interval_minutes ?? 5,
          },
          removed: Number(data.removed_indexed_count) || 0,
          total: Number(data.total_indexed) || 0,
          examples: Array.isArray(data.removed_indexed_examples)
            ? data.removed_indexed_examples
            : [],
        });
        return;
      }
      message.error(err?.info?.message || err?.message);
    },
  });

  const editRulesDirty = ignoreInput !== (source.ignore ?? []).join(', ');
  const { preview: editPreview } = useLocalFolderSourcePreview({
    path: source.root,
    enabled: editing && Boolean(source.root),
    recursive: source.recursive,
    ignoreText: ignoreInput,
    datasetId,
  });

  const removeMutation = useMutation({
    mutationFn: () => removeLocalFolderSource(datasetId),
    onSuccess: () => invalidate(),
    onError: (err: any) => message.error(err?.info?.message || err?.message),
  });

  const handleScan = () => scanMutation.mutate();
  const handleToggleEdit = () => setEditing((v) => !v);
  const handleRebuild = () => {
    const trimmed = rebuildPath.trim();
    rebuildMutation.mutate(trimmed || undefined);
  };
  const buildRulesBody = () => {
    const ignore = ignoreInput
      .split(/[,\n]/)
      .map((s) => s.trim())
      .filter(Boolean);
    const interval = Number(intervalInput) || 5;
    return { ignore, scan_interval_minutes: interval };
  };
  const handleSaveRules = () => {
    setShrinkPrompt(null);
    updateMutation.mutate(buildRulesBody());
  };

  const handleConfirmShrink = () => {
    if (!shrinkPrompt) return;
    // Submit the exact request snapshot the warning was computed for.
    updateMutation.mutate({ ...shrinkPrompt.body, confirm_remove: true });
  };
  const handleCancelShrink = () => setShrinkPrompt(null);
  const handleRemove = () => removeMutation.mutate();
  const handleIgnoreInput = (e: React.ChangeEvent<HTMLInputElement>) => {
    setShrinkPrompt(null);
    setIgnoreInput(e.target.value);
  };
  const handleIntervalInput = (e: React.ChangeEvent<HTMLInputElement>) => {
    setShrinkPrompt(null);
    setIntervalInput(e.target.value);
  };
  const handleRebuildPathInput = (e: React.ChangeEvent<HTMLInputElement>) =>
    setRebuildPath(e.target.value);

  const progress = source.progress;
  const unreachable =
    source.source_state === 'unreachable' || !source.path_exists;
  const replaced = source.source_state === 'replaced';
  const showProgress =
    progress &&
    (progress.running || progress.phase === 'error' || progress.done_items > 0);
  const skippedEntries = Object.entries(source.skipped_by_reason ?? {}).filter(
    ([, count]) => count > 0,
  );

  return (
    <div className="shrink-0 mb-3 rounded-lg border border-border-default bg-bg-card p-3 text-sm space-y-2.5">
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <FolderSync className="size-4 shrink-0 text-text-secondary" />
          <span className="shrink-0 font-medium">
            {t('knowledgeList.localSource.panelTitle')}
          </span>
          <span
            className="min-w-0 truncate text-xs text-text-secondary"
            title={source.root}
          >
            {source.root}
          </span>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <Button
            size="sm"
            variant="outline"
            disabled={datasetEditButtonDisabled || scanMutation.isPending}
            onClick={handleScan}
          >
            {scanMutation.isPending && (
              <Loader2 className="size-3.5 animate-spin" />
            )}
            {t('knowledgeList.localSource.scanNow')}
          </Button>
          <Button
            size="sm"
            variant="outline"
            disabled={datasetEditButtonDisabled}
            onClick={handleToggleEdit}
          >
            {editing
              ? t('common.cancel')
              : t('knowledgeList.localSource.editSettings')}
          </Button>
          <ConfirmDeleteDialog
            title={t('knowledgeList.localSource.unbindConfirmTitle')}
            content={{
              title: t('knowledgeList.localSource.unbindConfirmBody'),
            }}
            onOk={handleRemove}
          >
            <Button
              size="sm"
              variant="outline"
              disabled={datasetEditButtonDisabled || removeMutation.isPending}
            >
              {t('knowledgeList.localSource.unbind')}
            </Button>
          </ConfirmDeleteDialog>
        </div>
      </div>

      {editing && (
        <div className="rounded-md bg-bg-component p-2.5 space-y-2">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <span className="shrink-0 text-xs text-text-secondary">
              {t('knowledgeList.localSource.ignorePatterns')}
            </span>
            <Input
              value={ignoreInput}
              onChange={handleIgnoreInput}
              placeholder={t('knowledgeList.localSource.ignorePlaceholder')}
              className="h-8 min-w-[200px] flex-1 text-xs"
            />
            <span className="shrink-0 text-xs text-text-secondary">
              {t('knowledgeList.localSource.intervalLabel')}
            </span>
            <Input
              type="number"
              min={1}
              max={1440}
              value={intervalInput}
              onChange={handleIntervalInput}
              className="h-8 w-20 text-xs"
            />
            <Button
              size="sm"
              disabled={updateMutation.isPending}
              onClick={handleSaveRules}
            >
              {t('knowledgeList.localSource.saveSettings')}
            </Button>
          </div>
          {editPreview && (
            <div className="text-xs text-text-secondary">
              {t('knowledgeList.localSource.previewSummary', {
                count: editPreview.file_count,
                size: formatFileSize(editPreview.total_bytes),
              })}
              {editRulesDirty &&
              (editPreview.removed_indexed_count ?? 0) > 0 ? (
                <span className="text-state-warning">
                  {' · '}
                  {t('knowledgeList.localSource.shrinkPreviewHint', {
                    count: editPreview.removed_indexed_count,
                  })}
                </span>
              ) : null}
            </div>
          )}
          {editPreview?.removal_estimate_unavailable && (
            <div className="text-xs text-state-warning">
              {t('knowledgeList.localSource.removalEstimateUnavailable')}
            </div>
          )}
          {shrinkPrompt && (
            <div className="rounded border border-state-warning p-2 text-xs space-y-1.5">
              <div className="font-medium text-state-warning">
                {t('knowledgeList.localSource.shrinkConfirmBody', {
                  removed: shrinkPrompt.removed,
                  total: shrinkPrompt.total,
                })}
              </div>
              {shrinkPrompt.examples.length > 0 && (
                <div className="text-text-secondary break-all">
                  {shrinkPrompt.examples.slice(0, 3).join('、')}
                </div>
              )}
              <div className="flex items-center gap-2">
                <Button
                  size="sm"
                  disabled={updateMutation.isPending}
                  onClick={handleConfirmShrink}
                >
                  {t('knowledgeList.localSource.shrinkConfirmOk')}
                </Button>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={handleCancelShrink}
                >
                  {t('knowledgeList.localSource.shrinkCancel')}
                </Button>
              </div>
            </div>
          )}
        </div>
      )}

      {source.watcher_degraded && (
        <div className="rounded-md bg-bg-component p-2.5 text-xs space-y-1">
          <div className="font-medium text-state-warning">
            {t('knowledgeList.localSource.watcherDegradedTitle')}
          </div>
          <div className="text-text-secondary break-words">
            {source.watcher_degraded_reason ||
              t('knowledgeList.localSource.watcherDegradedBody')}
          </div>
        </div>
      )}

      {unreachable && (
        <div className="rounded-md bg-bg-component p-2.5 text-xs space-y-1">
          <div className="font-medium text-state-warning">
            {t('knowledgeList.localSource.unreachableTitle')}
          </div>
          <div className="text-text-secondary break-words">
            {t('knowledgeList.localSource.unreachableBody')}
          </div>
        </div>
      )}

      {replaced && (
        <div className="rounded-md bg-bg-component p-2.5 text-xs space-y-2">
          <div className="font-medium text-state-warning">
            {t('knowledgeList.localSource.replacedTitle')}
          </div>
          <div className="text-text-secondary break-words">
            {t('knowledgeList.localSource.replacedBody')}
          </div>
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <Input
              value={rebuildPath}
              onChange={handleRebuildPathInput}
              placeholder={t('knowledgeList.localSource.volumePathLabel')}
              className="h-8 min-w-[200px] flex-1 text-xs"
            />
            <Button
              size="sm"
              disabled={rebuildMutation.isPending || datasetEditButtonDisabled}
              onClick={handleRebuild}
            >
              {rebuildMutation.isPending && (
                <Loader2 className="size-3.5 animate-spin" />
              )}
              {t('knowledgeList.localSource.rebuildConfirm')}
            </Button>
          </div>
        </div>
      )}

      {showProgress && (
        <div className="space-y-1.5">
          <div className="flex min-w-0 flex-wrap items-center justify-between gap-2 text-xs">
            <span className="text-text-primary">
              {progress.percent_known
                ? `${progress.percent.toFixed(1)}% · `
                : ''}
              <EtaLabel progress={progress} />
            </span>
            <span className="text-text-secondary">
              {t('knowledgeList.localSource.progressAdded', {
                count: progress.added,
              })}{' '}
              ·{' '}
              {t('knowledgeList.localSource.progressUpdated', {
                count: progress.updated,
              })}{' '}
              ·{' '}
              {t('knowledgeList.localSource.progressSkipped', {
                count: progress.skipped,
              })}{' '}
              ·{' '}
              {t('knowledgeList.localSource.progressFailed', {
                count: progress.failed,
              })}
            </span>
          </div>
          <Progress
            value={progress.percent_known ? progress.percent : 0}
            className="h-1.5"
          />
          {progress.running && (progress.waiting_on?.length ?? 0) > 0 && (
            <div
              className="min-w-0 truncate text-xs text-text-secondary"
              title={progress.waiting_on.join(', ')}
            >
              {t('knowledgeList.localSource.waitingOn')}:{' '}
              {progress.waiting_on.join('、')}
            </div>
          )}
          {progress.phase === 'error' && progress.error_message && (
            <div className="text-xs text-state-error break-words">
              {t('knowledgeList.localSource.progressError')}:{' '}
              {progress.error_message}
            </div>
          )}
        </div>
      )}

      {skippedEntries.length > 0 && (
        <div className="text-xs text-text-secondary space-y-1">
          <div>
            {t('knowledgeList.localSource.skipLedgerTitle', {
              count: source.skipped_total,
            })}
            {' · '}
            {skippedEntries
              .map(([reason, count]) => {
                const label = t(
                  `knowledgeList.localSource.skipReason_${reason}`,
                  { defaultValue: reason },
                );
                return `${label} ${count}`;
              })
              .join(' / ')}
          </div>
          {(source.skipped_examples ?? []).slice(0, 3).map((item) => (
            <div
              key={item.rel}
              className="min-w-0 truncate"
              title={`${item.rel}: ${item.reason}`}
            >
              {item.rel}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
