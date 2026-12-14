import {
  BaseEdge,
  Edge,
  EdgeLabelRenderer,
  EdgeProps,
  getBezierPath,
  getSmoothStepPath,
  Position,
  useStore,
} from "@xyflow/react";
import { memo, useMemo } from "react";
import useGraphStore from "../../store";

import { useFetchAgent } from "@/hooks/use-agent-request";
import { cn } from "@/lib/utils";
import { isEmpty } from "lodash";
import { PointerEvent as ReactPointerEvent } from "react";
import { NodeHandleId, Operator } from "../../constant";
import {
  describeOrthogonalEdge,
  useCanvasEdgeRoute,
} from "../../utils/canvas-edge-route";
import {
  describeClearPath,
  wireCrossesNode,
} from "../../utils/canvas-wire-lane";

function InnerButtonEdge({
  id,
  sourceX,
  sourceY,
  targetX,
  targetY,
  sourcePosition,
  targetPosition,
  source,
  target,
  style = {},
  markerEnd,
  selected,
  data,
  sourceHandleId,
}: EdgeProps<Edge<{ isHovered: boolean }>>) {
  const { deleteEdgeById, getOperatorTypeFromId } = useGraphStore(
    (state) => state,
  );

  const route = useCanvasEdgeRoute((state) => state.route);
  const backwards = sourcePosition === Position.Right && sourceX - 20 > targetX;
  const backward = backwards
    ? (() => {
        const midX = (sourceX + targetX) / 2;
        const midY = sourceY + 130;
        const first = getSmoothStepPath({
          sourceX,
          sourceY,
          targetX: midX,
          targetY: midY,
          sourcePosition,
          targetPosition: Position.Right,
          borderRadius: 16,
          offset: 40,
        });
        const second = getSmoothStepPath({
          sourceX: midX,
          sourceY: midY,
          targetX,
          targetY,
          sourcePosition: Position.Left,
          targetPosition,
          borderRadius: 16,
          offset: 40,
        });
        return { paths: [first[0], second[0]], labelX: midX, labelY: midY };
      })()
    : null;
  const elbow = useStore(
    (state) => {
      if (backwards || route === "orthogonal") return null;
      const boxes: Array<{
        x: number;
        y: number;
        width: number;
        height: number;
      }> = [];
      for (const node of state.nodeLookup.values()) {
        if (node.id === source || node.id === target) continue;
        const origin = node.internals.positionAbsolute;
        if (!origin) continue;
        boxes.push({
          x: origin.x,
          y: origin.y,
          width: node.measured?.width ?? node.width ?? 200,
          height: node.measured?.height ?? node.height ?? 80,
        });
      }
      const sourcePoint = { x: sourceX, y: sourceY };
      const targetPoint = { x: targetX, y: targetY };
      const crosses = wireCrossesNode(sourcePoint, targetPoint, boxes);
      if (!crosses && targetX - sourceX <= 480) return null;
      const span = Math.max(targetX - sourceX, 48);
      const inset = Math.min(64, Math.max(32, span * 0.08));
      const nearTarget = targetX - inset;
      const nearSource = sourceX + inset;
      const verticalHits = (x: number) =>
        boxes.some(
          (box) =>
            x > box.x + 8 &&
            x < box.x + box.width - 8 &&
            box.y < Math.max(sourceY, targetY) - 8 &&
            box.y + box.height > Math.min(sourceY, targetY) + 8,
        );
      const jogX =
        verticalHits(nearTarget) && !verticalHits(nearSource)
          ? nearSource
          : nearTarget;
      return describeClearPath(sourcePoint, targetPoint, boxes, jogX);
    },
    (left, right) => (left?.path ?? "") === (right?.path ?? ""),
  );
  const orthogonal =
    !backward && !elbow && route === "orthogonal"
      ? describeOrthogonalEdge(
          { x: sourceX, y: sourceY },
          { x: targetX, y: targetY },
          0.62,
          0,
          1,
        )
      : null;
  const plain =
    backward || orthogonal || elbow
      ? null
      : getBezierPath({
          sourceX,
          sourceY,
          sourcePosition,
          targetX,
          targetY,
          targetPosition,
        });
  const edgePaths = backward?.paths ?? [
    elbow?.path ?? orthogonal?.path ?? plain?.[0] ?? "",
  ];
  const labelX =
    backward?.labelX ?? elbow?.labelX ?? orthogonal?.labelX ?? plain?.[1] ?? 0;
  const labelY =
    backward?.labelY ?? elbow?.labelY ?? orthogonal?.labelY ?? plain?.[2] ?? 0;
  const selectedStyle = useMemo(() => {
    return selected
      ? { strokeWidth: 1, stroke: "rgb(var(--accent-primary))" }
      : {};
  }, [selected]);

  const isTargetPlaceholder = useMemo(() => {
    return getOperatorTypeFromId(target) === Operator.Placeholder;
  }, [getOperatorTypeFromId, target]);

  const placeholderHighlightStyle = useMemo(() => {
    const isHighlighted = isTargetPlaceholder;
    return isHighlighted
      ? { strokeWidth: 2, stroke: "rgb(var(--accent-primary))" }
      : {};
  }, [isTargetPlaceholder]);

  const onEdgeClick = (event: ReactPointerEvent<HTMLButtonElement>) => {
    // pointerdown: React Flow may swallow click inside group nodes.
    event.stopPropagation();
    event.preventDefault();
    deleteEdgeById(id);
  };

  // highlight the nodes that the workflow passes through
  const { data: flowDetail } = useFetchAgent();

  const showHighlight = useMemo(() => {
    const path = flowDetail?.dsl?.path ?? [];
    const idx = path.findIndex((x) => x === target);
    if (idx !== -1) {
      let index = idx - 1;
      while (index >= 0) {
        if (path[index] === source) {
          return { strokeWidth: 1, stroke: "rgb(var(--accent-primary))" };
        }
        index--;
      }
      return {};
    }
    return {};
  }, [flowDetail?.dsl?.path, source, target]);

  const showDelete = useMemo(() => {
    return (
      (selected || data?.isHovered) &&
      sourceHandleId !== NodeHandleId.Tool &&
      sourceHandleId !== NodeHandleId.AgentBottom &&
      !target.startsWith(Operator.Tool) &&
      !isTargetPlaceholder
    );
  }, [data?.isHovered, isTargetPlaceholder, selected, sourceHandleId, target]);

  const activeMarkerEnd =
    selected || !isEmpty(showHighlight) || isTargetPlaceholder
      ? "url(#selected-marker)"
      : markerEnd;

  return (
    <>
      {edgePaths.map((path, index) => (
        <BaseEdge
          key={path}
          path={path}
          markerEnd={
            index === edgePaths.length - 1 ? activeMarkerEnd : undefined
          }
          style={{
            ...style,
            ...selectedStyle,
            ...showHighlight,
            ...placeholderHighlightStyle,
          }}
          className={cn("text-text-disabled")}
        />
      ))}

      {showDelete ? (
        <EdgeLabelRenderer>
          <div
            style={{
              position: "absolute",
              transform: `translate(-50%, -50%) translate(${labelX}px,${labelY}px)`,
              fontSize: 12,
              pointerEvents: "auto",
              zIndex: 1002,
            }}
            className="nodrag nopan"
          >
            <button
              className="size-5 border border-state-error text-state-error rounded-full leading-none bg-bg-canvas outline outline-bg-canvas"
              type="button"
              onPointerDown={onEdgeClick}
            >
              ×
            </button>
          </div>
        </EdgeLabelRenderer>
      ) : null}
    </>
  );
}

export const ButtonEdge = memo(InnerButtonEdge);
