import { CanvasBackgroundSetting } from "@/components/canvas/canvas-background";

export const WidgetSettingsGlobalKey = "sys.widget_settings";

// undefined: ownership has not been tracked yet. null: the store was cleared.
let graphOwnerId: string | null | undefined = undefined;
let activeAgentId: string | undefined;
let backgroundAttempt = 0;
const restoringCount = new Map<string, number>();
const unsettled = new Map<string, number>();
const confirmedUpdateTime = new Map<string, number>();
const confirmedBackground = new Map<string, CanvasBackgroundSetting>();
const restoredBase = new Map<string, Record<string, unknown>>();
const installedRestoreBackground = new Map<string, CanvasBackgroundSetting>();
const keepLocalBackground = new Set<string>();
const restoredDetailHold = new Map<string, unknown>();
const observedDetail = new Map<string, unknown>();
const queueIdleListeners = new Set<() => void>();
const pendingWidgets = new Map<string, unknown>();
const installedGraphs = new Map<string, string>();
const draftVariables = new Map<string, Record<string, unknown>>();

export function observeCanvasDetail(canvasId: string, detail: unknown): void {
  observedDetail.set(canvasId, detail);
}

export function retainRestoredGraph(canvasId: string): void {
  if (!observedDetail.has(canvasId)) return;
  restoredDetailHold.set(canvasId, observedDetail.get(canvasId));
}

export function shouldSkipRetainedDetail(
  canvasId: string,
  detail: unknown,
): boolean {
  if (!restoredDetailHold.has(canvasId)) return false;
  if (restoredDetailHold.get(canvasId) === detail) return true;
  restoredDetailHold.delete(canvasId);
  return false;
}

export function resetDraftSessionForTests(): void {
  graphOwnerId = undefined;
  activeAgentId = undefined;
  backgroundAttempt = 0;
  restoringCount.clear();
  unsettled.clear();
  confirmedUpdateTime.clear();
  confirmedBackground.clear();
  restoredBase.clear();
  installedRestoreBackground.clear();
  keepLocalBackground.clear();
  observedDetail.clear();
  restoredDetailHold.clear();
  queueIdleListeners.clear();
  pendingWidgets.clear();
  draftVariables.clear();
  installedGraphs.clear();
}

export function setGraphOwner(canvasId: string | null): void {
  graphOwnerId = canvasId;
}

export function getGraphOwner(): string | null | undefined {
  return graphOwnerId;
}

export function setActiveAgentId(canvasId: string | undefined): void {
  activeAgentId = canvasId;
}

export function getActiveAgentId(): string | undefined {
  return activeAgentId;
}

/**
 * A cleared store (owner null) is not a hydrated graph. An unset owner means
 * this session has not mounted the editor yet, which unit tests rely on.
 */
export function graphBelongsToCanvas(canvasId: string): boolean {
  if (activeAgentId && activeAgentId !== canvasId) return false;
  if (graphOwnerId === undefined) return true;
  return graphOwnerId === canvasId;
}

export function imageSelectionStillOnCanvas(startedOn?: string): boolean {
  return Boolean(startedOn) && activeAgentId === startedOn;
}

export function beginCanvasRestore(canvasId: string): void {
  restoringCount.set(canvasId, (restoringCount.get(canvasId) ?? 0) + 1);
  keepLocalBackground.delete(canvasId);
  pendingWidgets.delete(canvasId);
}

export function noteWidgetSettings(canvasId: string, settings: unknown): void {
  pendingWidgets.set(canvasId, settings);
}

export function clearWidgetSettings(canvasId: string): void {
  pendingWidgets.delete(canvasId);
}

export function noteDraftVariables(
  canvasId: string,
  variables: Record<string, unknown>,
): void {
  draftVariables.set(canvasId, variables);
}

export function readDraftVariables(
  canvasId: string,
): Record<string, unknown> | undefined {
  return draftVariables.get(canvasId);
}

export function clearDraftVariables(canvasId: string): void {
  draftVariables.delete(canvasId);
}

export function readInstalledGraph(canvasId: string): string {
  return installedGraphs.get(canvasId) ?? "";
}

export function noteInstalledGraph(canvasId: string, signature: string): void {
  installedGraphs.set(canvasId, signature);
}

export function readVariableBase(
  canvasId: string | undefined,
  cached: Record<string, unknown> | undefined,
): Record<string, unknown> {
  if (canvasId) {
    const drafted = draftVariables.get(canvasId);
    if (drafted) return drafted;
    const restored = restoredBase.get(canvasId)?.variables;
    if (restored && typeof restored === "object") {
      return restored as Record<string, unknown>;
    }
  }
  return cached ?? {};
}

export function overlayPendingWidgets<
  T extends { globals?: Record<string, unknown> | null },
>(canvasId: string, dsl: T): T {
  if (!pendingWidgets.has(canvasId)) return dsl;
  const settings = pendingWidgets.get(canvasId);
  const globals = { ...(dsl.globals ?? {}) };
  if (globals[WidgetSettingsGlobalKey] === settings) return dsl;
  globals[WidgetSettingsGlobalKey] = settings;
  return { ...dsl, globals };
}

export function endCanvasRestore(canvasId: string): void {
  const next = (restoringCount.get(canvasId) ?? 1) - 1;
  if (next <= 0) restoringCount.delete(canvasId);
  else restoringCount.set(canvasId, next);
}

export function isCanvasRestoring(canvasId: string): boolean {
  return (restoringCount.get(canvasId) ?? 0) > 0;
}

export function setRestoredDraftBase(
  canvasId: string,
  dsl: Record<string, unknown>,
): void {
  restoredBase.set(canvasId, dsl);
}

export function getRestoredDraftBase(
  canvasId: string,
): Record<string, unknown> | undefined {
  return restoredBase.get(canvasId);
}

export function clearRestoredDraftBase(canvasId: string): void {
  restoredBase.delete(canvasId);
}

export function keepLocalBackgroundAfterRestore(canvasId: string): void {
  keepLocalBackground.add(canvasId);
}

export function consumeKeepLocalBackground(canvasId: string): boolean {
  return keepLocalBackground.delete(canvasId);
}

export function hasKeepLocalBackground(canvasId: string): boolean {
  return keepLocalBackground.has(canvasId);
}

export function beginDraftSave(canvasId: string): void {
  unsettled.set(canvasId, (unsettled.get(canvasId) ?? 0) + 1);
}

export function endDraftSave(canvasId: string): void {
  const next = (unsettled.get(canvasId) ?? 1) - 1;
  if (next <= 0) unsettled.delete(canvasId);
  else unsettled.set(canvasId, next);
  if (next <= 0) {
    for (const listener of queueIdleListeners) listener();
  }
}

export function onDraftQueueIdle(listener: () => void): () => void {
  queueIdleListeners.add(listener);
  return () => {
    queueIdleListeners.delete(listener);
  };
}

export function hasUnsettledDraftSave(canvasId: string): boolean {
  return (unsettled.get(canvasId) ?? 0) > 0;
}

export function nextBackgroundAttempt(): number {
  backgroundAttempt += 1;
  return backgroundAttempt;
}

export function noteConfirmedDraft(canvasId: string, updateTime: number): void {
  const current = confirmedUpdateTime.get(canvasId) ?? 0;
  if (updateTime >= current) confirmedUpdateTime.set(canvasId, updateTime);
}

export function isDetailOlderThanConfirmed(
  canvasId: string,
  updateTime: unknown,
): boolean {
  const confirmed = confirmedUpdateTime.get(canvasId);
  if (confirmed == null || typeof updateTime !== "number") return false;
  return updateTime < confirmed;
}

export function noteConfirmedBackground(
  canvasId: string,
  setting: CanvasBackgroundSetting,
): void {
  confirmedBackground.set(canvasId, setting);
}

export function readConfirmedBackground(
  canvasId: string,
): CanvasBackgroundSetting | undefined {
  return confirmedBackground.get(canvasId);
}

export function installRestoredBackground(
  canvasId: string,
  setting: CanvasBackgroundSetting,
): void {
  installedRestoreBackground.set(canvasId, setting);
}

export function consumeInstalledRestoreBackground(
  canvasId: string,
): CanvasBackgroundSetting | undefined {
  const setting = installedRestoreBackground.get(canvasId);
  installedRestoreBackground.delete(canvasId);
  return setting;
}
