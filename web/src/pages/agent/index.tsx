import { PipelinePreview } from '@/ee/pages/agent/pipeline-preview';
import EmbedDialog, {
  defaultWidgetSettings,
  type WidgetSettings,
} from '@/components/embed-dialog';
import { useShowEmbedModal } from '@/components/embed-dialog/use-show-embed-dialog';
import { canvasHeaderChromeClass } from '@/components/canvas/canvas-background';
import { PageFrame } from '@/components/page-frame';
import { PageHeader } from '@/components/page-header';
import { cn } from '@/lib/utils';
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
import { useFetchAgent, useSaveAgent } from '@/hooks/use-agent-request';
import {
  ModelResourceAccessUserIdContext,
  ModelResourceTenantIdContext,
} from '@/hooks/use-llm-request';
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
import { ComponentPropsWithoutRef, useCallback, useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { useParams } from 'react-router';
import AgentCanvas from './canvas';
import { useCanvasHeaderSetting } from './hooks/use-canvas-background';
import { DropdownProvider } from './canvas/context';
import { CanvasChecklist } from './components/canvas-checklist';
import { PublishConfirmDialog } from './components/publish-confirm-dialog';
import { ResourceTenantIdContext } from './context';
import { GlobalParamSheet } from './gobal-variable-sheet';
import { useBuildDslData } from './hooks/use-build-dsl';
import {
  getRestoredDraftBase,
  graphBelongsToCanvas,
  isCanvasRestoring,
  clearWidgetSettings,
  noteWidgetSettings,
} from './hooks/draft-session';
import { useCanvasChecklist } from './hooks/use-canvas-checklist';
import { useHandleExportJsonFile } from './hooks/use-export-json';
import { useIsPipeline } from './hooks/use-is-pipeline';
import { useIsWebhookMode } from './hooks/use-is-webhook';
import {
  enqueueCanvasDraft,
  useSaveGraph,
  useSaveGraphBeforeOpeningDebugDrawer,
  useWatchAgentChange,
} from './hooks/use-save-graph';
import { OnlineUsers } from '@/ee/pages/agent/online-users';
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
  const headerSetting = useCanvasHeaderSetting();
  const headerChrome = canvasHeaderChromeClass(headerSetting);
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
      const restoring = isCanvasRestoring(id);
      const owned = graphBelongsToCanvas(id);
      if (!owned && !restoring) return;

      const captured = owned ? buildDslData() : getRestoredDraftBase(id);
      noteWidgetSettings(id, widgetSettings);
      const withWidgets = (
        dsl: ReturnType<typeof buildDslData> | Record<string, unknown>,
      ) => ({
        ...dsl,
        globals: {
          ...(typeof dsl.globals === 'object' && dsl.globals
            ? dsl.globals
            : {}),
          [AgentWidgetSettingsGlobalKey]: widgetSettings,
        },
      });
      return enqueueCanvasDraft(id, async () => {
        const stillOwned = graphBelongsToCanvas(id);
        const stillRestoring = isCanvasRestoring(id);
        if (!stillOwned && !stillRestoring) return undefined;
        const base = stillOwned
          ? buildDslData()
          : (getRestoredDraftBase(id) ?? captured);
        if (!base) return undefined;
        noteWidgetSettings(id, widgetSettings);
        const response = await saveAgent({
          id,
          title: agentDetail.title,
          dsl: withWidgets(base),
        });
        if (!response || response.code !== 0) clearWidgetSettings(id);
        return response;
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
            headerChrome,
          )}
        >
          <section>
            <div
              className={cn(
                'text-xs pl-2.5',
                headerSetting.mode === 'color'
                  ? 'text-current'
                  : 'text-text-secondary',
              )}
            >
              {t('flow.autosaved')} {time}
            </div>
          </section>
          <div className="flex items-center gap-5">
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
