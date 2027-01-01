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

import { canvasHeaderChrome } from '@/components/canvas/canvas-background';
import './canvas-header-chrome.css';
import { PipelinePreview } from '@/ee/pages/agent/pipeline-preview';
import EmbedDialog, {
  defaultWidgetSettings,
  type WidgetSettings,
} from '@/components/embed-dialog';
import { useShowEmbedModal } from '@/components/embed-dialog/use-show-embed-dialog';
import { PageFrame } from '@/components/page-frame';
import { PageHeader } from '@/components/page-header';
import { Button, ButtonLoading } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { SharedFrom } from '@/constants/chat';
import { useSetModalState } from '@/hooks/common-hooks';
import {
  bumpCanvasDraftEpoch,
  enqueueCanvasDraft,
} from '@/hooks/canvas-draft-queue';
import { useFetchAgent, useSaveAgent } from '@/hooks/use-agent-request';
import {
  ModelResourceAccessUserIdContext,
  ModelResourceTenantIdContext,
} from '@/hooks/use-llm-request';
import { Operator } from './constant';
import useGraphStore from './store';
import { useFetchCanvasPresence } from '@/ee/hooks/use-agent-presence';
import { AgentEditGuard } from '@/ee/pages/agent/agent-edit-guard';
import { hasReadPermission } from '@/ee/utils/permission-util';
import { ReactFlowProvider } from '@xyflow/react';
import {
  CirclePlay,
  Ellipsis,
  LaptopMinimalCheck,
  MessageSquareCode,
  ScreenShare,
  Upload,
} from 'lucide-react';
import { cn } from '@/lib/utils';
import { ComponentPropsWithoutRef, useCallback, useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { useParams } from 'react-router';
import AgentCanvas from './canvas';
import { DropdownProvider } from './canvas/context';
import { CanvasChecklist } from './components/canvas-checklist';
import { PublishConfirmDialog } from './components/publish-confirm-dialog';
import { ResourceTenantIdContext } from './context';
import { GlobalParamSheet } from './gobal-variable-sheet';
import { useBuildDslData } from './hooks/use-build-dsl';
import { useCanvasChecklist } from './hooks/use-canvas-checklist';
import { useHandleExportJsonFile } from './hooks/use-export-json';
import { useIsPipeline } from './hooks/use-is-pipeline';
import { useIsWebhookMode } from './hooks/use-is-webhook';
import {
  useSaveGraph,
  useSaveGraphBeforeOpeningDebugDrawer,
  useWatchAgentChange,
} from './hooks/use-save-graph';
import { OnlineUsers } from '@/ee/pages/agent/online-users';
import useGraphStore from './store';
import { useAgentHistoryManager } from './use-agent-history-manager';
import WebhookSheet from './webhook-sheet';

/**
 * Standardizes dropdown menu item styling for agent management actions.
 */
function AgentDropdownMenuItem({
  children,
  ...props
}: ComponentPropsWithoutRef<typeof DropdownMenuItem>) {
  return (
    <DropdownMenuItem className="justify-start" {...props}>
      {children}
    </DropdownMenuItem>
  );
}

const AgentWidgetSettingsGlobalKey = 'sys.widget_settings';

/**
 * Displays the agent editor and persists agent-scoped widget defaults in DSL globals.
 */
export default function Agent() {
  const { id } = useParams();
  const isPipeline = useIsPipeline();
  const {
    visible: chatDrawerVisible,
    hideModal: hideChatDrawer,
    showModal: showChatDrawer,
  } = useSetModalState();
  const { t } = useTranslation();
  useAgentHistoryManager();

  const { handleExportJson } = useHandleExportJsonFile();
  const { saveGraph, loading, canEdit } = useSaveGraph();
  // Manual Save is a draft save, same as auto-save: it refreshes the live
  // canvas without minting a user_canvas_version row. Publishing does that.
  const handleSave = useCallback(async () => {
    await saveGraph(undefined, undefined, undefined, true);
  }, [saveGraph]);
  const handlePublish = useCallback(
    async (alias?: string) => {
      await saveGraph(undefined, undefined, true, undefined, alias);
    },
    [saveGraph],
  );
  const nodes = useGraphStore((state) => state.nodes);
  // Draft saving stays allowed with legacy multi-Extractor canvases; only
  // publishing is blocked (mirrors the server-side publish check).
  const extractorCount = useMemo(
    () =>
      nodes.filter(
        (node) =>
          node.data?.label === Operator.Extractor ||
          node.id.startsWith(`${Operator.Extractor}:`),
      ).length,
    [nodes],
  );
  const publishDisabled = isPipeline && extractorCount > 1;
  const { data: agentDetail } = useFetchAgent();
  // The checklist displays all issues; Run separately checks blocking rules.
  const { issues } = useCanvasChecklist({
    resourceTenantId: agentDetail?.tenant_id,
    ownerUserId: agentDetail?.user_id || null,
  });
  const { buildDslData } = useBuildDslData();
  const { saveAgent, loading: savingWidgetSettings } = useSaveAgent(false);
  const { handleRun } = useSaveGraphBeforeOpeningDebugDrawer(showChatDrawer);
  const { showEmbedModal, hideEmbedModal, embedVisible, beta } =
    useShowEmbedModal();
  const time = useWatchAgentChange(chatDrawerVisible);
  const isWebhookMode = useIsWebhookMode();
  const canvasBackground = useGraphStore((state) => state.canvasBackground);
  const headerChrome = canvasHeaderChrome(canvasBackground);

  const {
    visible: webhookTestSheetVisible,
    hideModal: hideWebhookTestSheet,
    showModal: showWebhookTestSheet,
  } = useSetModalState();

  const {
    visible: globalParamSheetVisible,
    showModal: showGlobalParamSheet,
    hideModal: hideGlobalParamSheet,
  } = useSetModalState();

  const handleButtonRunClick = useCallback(async () => {
    if (isWebhookMode) {
      if (!canEdit) {
        showWebhookTestSheet();
        return;
      }
      if ((await saveGraph())?.code === 0) showWebhookTestSheet();
    } else {
      handleRun();
    }
  }, [canEdit, handleRun, isWebhookMode, saveGraph, showWebhookTestSheet]);

  const handleEmbedClick = useCallback(() => {
    showEmbedModal();
  }, [showEmbedModal]);

  // Single source for the Run button so the tooltip gating in the JSX below
  // doesn't duplicate it.
  const runButton = (
    <Button
      data-testid="agent-run"
      variant={'secondary'}
      onClick={handleButtonRunClick}
    >
      <CirclePlay />
      {t('flow.run')}
    </Button>
  );

  const { data: presence } = useFetchCanvasPresence();
  const operatorPermission = presence.operator_permission ?? 0;
  const initialWidgetSettings = useMemo<WidgetSettings>(() => {
    const widgetSettings =
      agentDetail?.dsl?.globals?.[AgentWidgetSettingsGlobalKey];

    return {
      ...defaultWidgetSettings,
      ...(widgetSettings && typeof widgetSettings === 'object'
        ? widgetSettings
        : {}),
    };
  }, [agentDetail]);

  const handleSaveWidgetSettings = useCallback(
    async (widgetSettings: WidgetSettings) => {
      if (!canEdit || !id) return;

      return enqueueCanvasDraft(id, async () => {
        const dsl = buildDslData();
        const saved = await saveAgent({
          id,
          title: agentDetail.title,
          dsl: {
            ...dsl,
            globals: {
              ...dsl.globals,
              [AgentWidgetSettingsGlobalKey]: widgetSettings,
            },
          },
        });
        if (saved?.code === 0) bumpCanvasDraftEpoch(id);
        return saved;
      });
    },
    [agentDetail.title, buildDslData, canEdit, id, saveAgent],
  );

  return (
    <section className="h-full" data-testid="agent-detail">
      <PageFrame className="relative">
        <PageHeader
          className={cn(
            'absolute inset-x-0 top-0 z-10 bg-transparent pl-0',
            headerChrome.header,
          )}
        >
          <section className={headerChrome.plate}>
            <div className="text-xs text-text-secondary pl-2.5">
              {t('flow.autosaved')} {time}
            </div>
          </section>
          <div className={cn('flex items-center gap-5', headerChrome.plate)}>
            <OnlineUsers></OnlineUsers>
            <AgentEditGuard canEdit={canEdit}>
              <ButtonLoading
                variant={'secondary'}
                onClick={handleSave}
                loading={loading}
              >
                <LaptopMinimalCheck /> {t('flow.saveDraft')}
              </ButtonLoading>

              {/* <PublishConfirmDialog
              agentDetail={agentDetail}
              loading={loading}
              onPublish={() => saveGraph(undefined, undefined, true)}
              onBeforeOpen={hasBlockingIssues}
            /> */}
              <PublishConfirmDialog
                agentDetail={agentDetail}
                loading={loading}
                onPublish={handlePublish}
                disabled={publishDisabled}
                disabledReason={
                  publishDisabled
                    ? t('flow.version.multipleExtractorsPublishHint')
                    : undefined
                }
              />
            </AgentEditGuard>
            {isPipeline ? <PipelinePreview /> : runButton}
            <CanvasChecklist issues={issues} />
            {isPipeline ? (
              <Button variant="secondary" onClick={handleExportJson}>
                <Upload />
                {t('flow.export')}
              </Button>
            ) : (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button
                    variant="secondary"
                    size="icon"
                    aria-label={t('flow.management')}
                  >
                    <Ellipsis />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent>
                  {hasReadPermission(operatorPermission) && (
                    <AgentDropdownMenuItem onClick={showGlobalParamSheet}>
                      <MessageSquareCode />
                      {t('flow.conversationVariable')}
                    </AgentDropdownMenuItem>
                  )}
                  <AgentDropdownMenuItem onClick={handleExportJson}>
                    <Upload />
                    {t('flow.export')}
                  </AgentDropdownMenuItem>
                  {location.hostname !== 'cloud.ragflow.io' && (
                    <>
                      <DropdownMenuSeparator />
                      <AgentDropdownMenuItem onClick={handleEmbedClick}>
                        <ScreenShare />
                        {t('common.embedIntoSite')}
                      </AgentDropdownMenuItem>
                    </>
                  )}
                </DropdownMenuContent>
              </DropdownMenu>
            )}
          </div>
        </PageHeader>
        <ModelResourceTenantIdContext.Provider value={agentDetail?.tenant_id}>
          <ModelResourceAccessUserIdContext.Provider
            value={agentDetail?.user_id || null}
          >
            <ResourceTenantIdContext.Provider value={agentDetail?.tenant_id}>
              <ReactFlowProvider>
                <DropdownProvider>
                  <AgentCanvas
                    className="h-full"
                    drawerVisible={chatDrawerVisible}
                    hideDrawer={hideChatDrawer}
                    readOnly={!canEdit}
                  ></AgentCanvas>
                </DropdownProvider>
              </ReactFlowProvider>
            </ResourceTenantIdContext.Provider>
          </ModelResourceAccessUserIdContext.Provider>
        </ModelResourceTenantIdContext.Provider>
      </PageFrame>
      {embedVisible && (
        <EmbedDialog
          visible={embedVisible}
          hideModal={hideEmbedModal}
          token={id!}
          from={SharedFrom.Agent}
          beta={beta}
          isAgent
          initialWidgetSettings={initialWidgetSettings}
          onSaveWidgetSettings={handleSaveWidgetSettings}
          savingWidgetSettings={savingWidgetSettings}
        ></EmbedDialog>
      )}
      {globalParamSheetVisible && (
        <GlobalParamSheet
          data={{}}
          hideModal={hideGlobalParamSheet}
          readOnly={!canEdit}
        ></GlobalParamSheet>
      )}
      {webhookTestSheetVisible && (
        <WebhookSheet hideModal={hideWebhookTestSheet}></WebhookSheet>
      )}
    </section>
  );
}
