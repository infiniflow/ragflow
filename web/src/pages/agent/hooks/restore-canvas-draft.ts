import {
  canvasBackgroundFromDsl,
  noteCanvasDraftRestored,
  useDraftCanvasBackground,
  writeStoredCanvasBackground,
} from '@/components/canvas/canvas-background';
import { DSL } from '@/interfaces/database/agent';
import useGraphStore from '../store';
import { dslToGraph } from '../utils/dsl-bridge';
import {
  beginCanvasRestore,
  endCanvasRestore,
  getActiveAgentId,
  getGraphOwner,
  hasKeepLocalBackground,
  installRestoredBackground,
  noteConfirmedBackground,
  retainRestoredGraph,
  setGraphOwner,
  setRestoredDraftBase,
} from './draft-session';
import { enqueueDraftSave } from './use-save-graph';

/**
 * Apply a version only after draft writes already queued for this canvas.
 * A background change made while this waits is rebuilt onto the restored
 * graph instead of sending the pre-restore snapshot.
 */
export function queueCanvasRestore(
  canvasId: string,
  restoredDsl: DSL | undefined,
  apply: () => Promise<boolean>,
): Promise<boolean> {
  beginCanvasRestore(canvasId);
  return enqueueDraftSave(async () => {
    try {
      const applied = await apply();
      if (!applied) return false;
      const editorIsThisCanvas =
        getActiveAgentId() === canvasId || getGraphOwner() === canvasId;
      if (applied && restoredDsl && editorIsThisCanvas) {
        const graph = dslToGraph(restoredDsl);
        const store = useGraphStore.getState();
        store.setNodes(graph.nodes);
        store.setEdges(graph.edges);
        setGraphOwner(canvasId);
        setRestoredDraftBase(canvasId, restoredDsl as Record<string, unknown>);
        if (!hasKeepLocalBackground(canvasId)) {
          const restoredBackground = canvasBackgroundFromDsl(restoredDsl);
          noteConfirmedBackground(canvasId, restoredBackground);
          installRestoredBackground(canvasId, restoredBackground);
          const draft = useDraftCanvasBackground.getState();
          draft.setSetting(canvasId, restoredBackground);
          draft.releaseHold(canvasId);
          writeStoredCanvasBackground(canvasId, restoredBackground);
        }
        retainRestoredGraph(canvasId);
      }
      if (!hasKeepLocalBackground(canvasId)) {
        noteCanvasDraftRestored(canvasId);
      }
      return true;
    } finally {
      endCanvasRestore(canvasId);
    }
  });
}
