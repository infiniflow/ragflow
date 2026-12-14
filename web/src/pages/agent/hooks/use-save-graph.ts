import message from "@/components/ui/message";
import { ModelTypeMap } from "@/components/model-tree-select";
import { useModelValidIds } from "@/hooks/use-llm-request";
import { Operator } from "../constant";
import { useFetchAgent, useSaveAgent } from "@/hooks/use-agent-request";
import { useFetchCanvasPresence } from "@/ee/hooks/use-agent-presence";
import { useCanEditAgent } from "@/ee/pages/agent/can-edit-agent";
import {
  GlobalVariableType,
  RAGFlowNodeType,
} from "@/interfaces/database/agent";
import {
  applyCanvasBackground,
  type CanvasBackgroundSetting,
} from "@/components/canvas/canvas-background";
import { formatDate } from "@/utils/date";
import i18n from "@/locales/config";
import { useDebounceEffect } from "ahooks";
import { useCallback, useEffect, useRef, useState } from "react";
import { useParams } from "react-router";
import useGraphStore from "../store";
import { collectCanvasIssues } from "../utils/canvas-checklist";
import { dslToGraph } from "../utils/dsl-bridge";
import {
  beginDraftSave,
  endDraftSave,
  getActiveAgentId,
  getGraphOwner,
  getRestoredDraftBase,
  graphBelongsToCanvas,
  isCanvasRestoring,
  noteDraftVariables,
  noteInstalledGraph,
  overlayPendingWidgets,
  readInstalledGraph,
  setGraphOwner,
  setRestoredDraftBase,
} from "./draft-session";
import { useBuildDslData } from "./use-build-dsl";

function mergeVariableEdit<
  T extends {
    variables?: Record<string, GlobalVariableType>;
    globals?: Record<string, unknown> | null;
  },
>(
  dsl: T,
  previous: Record<string, GlobalVariableType>,
  next: Record<string, GlobalVariableType>,
): T {
  const variables = { ...(dsl.variables ?? {}) };
  const globals = { ...(dsl.globals ?? {}) };
  for (const key of Object.keys(previous)) {
    if (key in next) continue;
    delete variables[key];
    delete globals[`env.${key}`];
  }
  for (const key of Object.keys(next)) {
    if (JSON.stringify(previous[key]) === JSON.stringify(next[key])) continue;
    variables[key] = next[key];
    globals[`env.${key}`] = next[key]?.value;
  }
  return { ...dsl, variables, globals };
}

let draftSaveQueue: Promise<unknown> = Promise.resolve();

export function enqueueDraftSave<T>(run: () => Promise<T>): Promise<T> {
  const task = draftSaveQueue.then(run, run);
  draftSaveQueue = task.then(
    () => undefined,
    () => undefined,
  );
  return task;
}

export function enqueueCanvasDraft<T>(
  canvasId: string,
  run: () => Promise<T>,
): Promise<T> {
  beginDraftSave(canvasId);
  return enqueueDraftSave(run).finally(() => {
    endDraftSave(canvasId);
  });
}

function graphSignature(
  nodes: Array<{
    id: string;
    position: { x: number; y: number };
    data?: unknown;
  }>,
  edges: Array<{
    source: string;
    target: string;
    sourceHandle?: string | null;
  }>,
) {
  const nodePart = nodes
    .map(
      (node) =>
        `${node.id}:${node.position.x}:${node.position.y}:${JSON.stringify(
          "data" in node ? node.data : {},
        )}`,
    )
    .join("|");
  const edgePart = edges
    .map((edge) => `${edge.source}:${edge.target}:${edge.sourceHandle ?? ""}`)
    .join("|");
  return `${nodePart}#${edgePart}`;
}

export const useSaveGraph = (
  showMessage: boolean = true,
  skipDetailRefresh: boolean = false,
) => {
  const { data } = useFetchAgent();
  const { data: presence } = useFetchCanvasPresence();
  const canEdit = useCanEditAgent(
    presence.operator_permission ?? 0,
    data?.tenant_id,
  );
  const { saveAgent, loading } = useSaveAgent(showMessage, skipDetailRefresh);
  const { id } = useParams();
  const { buildDslData } = useBuildDslData();
  const detailRef = useRef(data);
  detailRef.current = data;

  // Draft saving is independent of run-readiness checks.
  const saveGraph = useCallback(
    (
      currentNodes?: RAGFlowNodeType[],
      otherParam?: {
        globalVariables?: Record<string, GlobalVariableType>;
        canvasBackground?: CanvasBackgroundSetting;
      },
      release?: boolean,
      autosave?: boolean,
      alias?: string,
    ) => {
      if (!id || !canEdit) {
        return Promise.resolve(undefined);
      }
      const report = (error: unknown) => {
        message.error(
          error instanceof Error && error.message
            ? error.message
            : i18n.t("message.requestError"),
        );
      };
      const extra: {
        release?: string;
        autosave?: boolean;
        alias?: string;
      } = {};
      if (release) extra.release = "true";
      // autosave refreshes the live draft and never mints a version.
      if (autosave) extra.autosave = true;
      if (alias) extra.alias = alias;

      const send = async (dsl: ReturnType<typeof buildDslData>) => {
        try {
          const payload = overlayPendingWidgets(id, dsl);
          const response = await saveAgent({
            id,
            title: data.title,
            dsl: payload,
            ...extra,
          });
          if (response?.code === 0 && getActiveAgentId() === id) {
            const graph = dslToGraph(payload);
            const store = useGraphStore.getState();
            const current = graphSignature(store.nodes, store.edges);
            const known = readInstalledGraph(id);
            if (getGraphOwner() !== id || current === known) {
              store.setNodes(graph.nodes);
              store.setEdges(graph.edges);
              setGraphOwner(id);
            } else {
              const present = new Set(store.nodes.map((node) => node.id));
              const added = graph.nodes.filter((node) => !present.has(node.id));
              if (added.length > 0) store.setNodes([...store.nodes, ...added]);
              const edgeIds = new Set(store.edges.map((edge) => edge.id));
              const addedEdges = graph.edges.filter(
                (edge) => !edgeIds.has(edge.id),
              );
              if (addedEdges.length > 0) {
                store.setEdges([...store.edges, ...addedEdges]);
              }
            }
            const latest = useGraphStore.getState();
            noteInstalledGraph(
              id,
              graphSignature(latest.nodes, latest.edges),
            );
          }
          return response;
        } catch (error) {
          report(error);
          return undefined;
        }
      };

      const rememberVariables = (dsl: {
        variables?: Record<string, unknown>;
        globals?: Record<string, unknown> | null;
      }) => {
        if (!id || !dsl.variables) return;
        noteDraftVariables(id, dsl.variables);
        const base = getRestoredDraftBase(id);
        if (!base) return;
        setRestoredDraftBase(id, {
          ...base,
          variables: dsl.variables,
          globals: {
            ...(typeof base.globals === "object" && base.globals
              ? base.globals
              : {}),
            ...(dsl.globals ?? {}),
          },
        });
      };

      const persist = (dsl: ReturnType<typeof buildDslData>) =>
        enqueueCanvasDraft(id, async () => {
          const response = await send(dsl);
          if (response?.code === 0 && otherParam?.globalVariables) {
            rememberVariables(dsl);
          }
          return response;
        });

      const chosenBackground = otherParam?.canvasBackground;

      // A restore is already queued. Snapshotting now would capture the
      // pre-restore graph and overwrite the version when this write runs.
      // Only an explicit background choice is applied; other saves keep the
      // background that is on the draft when they run.
      if (isCanvasRestoring(id)) {
        const previousVariables = detailRef.current?.dsl?.variables ?? {};
        return enqueueCanvasDraft(id, async () => {
          if (!graphBelongsToCanvas(id)) return undefined;
          let dsl = buildDslData(currentNodes);
          if (otherParam?.globalVariables) {
            dsl = mergeVariableEdit(
              dsl,
              previousVariables,
              otherParam.globalVariables,
            );
          }
          if (chosenBackground) {
            dsl = applyCanvasBackground(dsl, chosenBackground);
          }
          const response = await send(dsl);
          if (response?.code === 0 && otherParam?.globalVariables) {
            rememberVariables(dsl);
          }
          return response;
        });
      }

      // The store may already belong to another canvas (image decode finished
      // after navigation). Do not write that graph onto this id.
      if (!graphBelongsToCanvas(id)) {
        return Promise.resolve(undefined);
      }

      try {
        return persist(
          buildDslData(
            currentNodes,
            otherParam?.globalVariables
              ? { globalVariables: otherParam.globalVariables }
              : undefined,
          ),
        );
      } catch (error) {
        report(error);
        return Promise.resolve(undefined);
      }
    },
    [id, data.title, buildDslData, saveAgent, canEdit],
  );

  return { saveGraph, loading, canEdit };
};

export const useSaveGraphBeforeOpeningDebugDrawer = (show: () => void) => {
  const { saveGraph, loading, canEdit } = useSaveGraph();
  const { data: agent, loading: agentLoading } = useFetchAgent();
  const { resolveValidIds } = useModelValidIds(
    ModelTypeMap.llm_id,
    agent?.tenant_id,
    agentLoading ? null : (agent?.user_id ?? null),
  );

  const handleRun = useCallback(
    async (nextNodes?: RAGFlowNodeType[]) => {
      const { nodes, edges, editedNodeFormIds } = useGraphStore.getState();
      const inputs = { nodes: nextNodes ?? nodes, edges, editedNodeFormIds };
      let issue = collectCanvasIssues({
        nodes: nextNodes ?? nodes,
        edges,
        editedNodeFormIds,
      }).find((issue) => issue.blocksRun);
      if (
        !issue &&
        inputs.nodes.some((node) => node.data?.label === Operator.Agent)
      ) {
        try {
          const modelValidIds = await resolveValidIds();
          issue = collectCanvasIssues({ ...inputs, modelValidIds }).find(
            (issue) => issue.blocksRun,
          );
        } catch {
          message.error(i18n.t("common.modelUnavailable"));
          return;
        }
      }
      if (issue) {
        message.error(
          `${issue.nodeName}: ${i18n.t(issue.messageKey, issue.messageParams)}`,
        );
        return;
      }
      if (canEdit) {
        const saveRet = await saveGraph(nextNodes, undefined, undefined, true);
        if (saveRet?.code !== 0) return;
      }

      // Read-only operators run the persisted canvas without updating it.
      show();
    },
    [saveGraph, show, resolveValidIds, canEdit],
  );

  return { handleRun, loading };
};

export function shouldAutosaveCanvas({
  chatDrawerVisible,
  agentId,
  agentLoaded,
  nodeCount,
  edgeCount,
}: {
  chatDrawerVisible: boolean;
  agentId?: string;
  agentLoaded: boolean;
  nodeCount: number;
  edgeCount: number;
}): boolean {
  if (chatDrawerVisible) {
    return false;
  }
  if (!agentId || !agentLoaded) {
    return false;
  }
  // An empty store is the Zustand default and also the fallback when DSL has
  // not been applied yet. Autosaving it would PUT components:{} over a real
  // pipeline (#18771). Explicit Save still persists an empty canvas.
  if (nodeCount === 0 && edgeCount === 0) {
    return false;
  }
  return true;
}

export const useWatchAgentChange = (chatDrawerVisible: boolean) => {
  const [time, setTime] = useState<string>();
  const { id } = useParams();
  const nodes = useGraphStore((state) => state.nodes);
  const edges = useGraphStore((state) => state.edges);
  const { saveGraph, canEdit } = useSaveGraph(false, true);
  const { data: flowDetail } = useFetchAgent();

  const setSaveTime = useCallback((updateTime: number) => {
    setTime(formatDate(updateTime));
  }, []);

  useEffect(() => {
    setSaveTime(flowDetail?.update_time);
  }, [flowDetail, setSaveTime]);

  const saveAgent = useCallback(async () => {
    if (
      !shouldAutosaveCanvas({
        chatDrawerVisible,
        agentId: id,
        agentLoaded: Boolean(flowDetail?.id),
        nodeCount: nodes.length,
        edgeCount: edges.length,
      }) ||
      !canEdit
    ) {
      return;
    }
    const ret = await saveGraph(undefined, undefined, undefined, true);
    if (ret?.data?.update_time) {
      setSaveTime(ret.data.update_time);
    }
  }, [
    chatDrawerVisible,
    edges.length,
    flowDetail?.id,
    id,
    nodes.length,
    saveGraph,
    setSaveTime,
    canEdit,
  ]);

  useDebounceEffect(
    () => {
      saveAgent();
    },
    [nodes, edges],
    {
      wait: 1000 * 20,
    },
  );

  return time;
};
