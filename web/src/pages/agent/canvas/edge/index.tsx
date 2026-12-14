import {
  BaseEdge,
  Edge,
  EdgeLabelRenderer,
  EdgeProps,
  getBezierPath,
  getSmoothStepPath,
  Position,
  useStore,
} from '@xyflow/react';
import { memo, useMemo } from 'react';
import useGraphStore from '../../store';

import { useFetchAgent } from '@/hooks/use-agent-request';
import { cn } from '@/lib/utils';
import { isEmpty } from 'lodash';
import { PointerEvent as ReactPointerEvent } from 'react';
import { NodeHandleId, Operator } from '../../constant';
import {
  describeOrthogonalEdge,
  useCanvasEdgeRoute,
} from '../../utils/canvas-edge-route';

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
  const blocked = useStore((state) => {
    if (backwards || route === 'orthogonal') return false;
    const span = targetX - sourceX;
    const left = Math.min(sourceX, targetX) + 28;
    const right = Math.max(sourceX, targetX) - 28;
    const top = Math.min(sourceY, targetY);
    const bottom = Math.max(sourceY, targetY);
    const sameRow = Math.abs(sourceY - targetY) < 12;
    const lineY = (sourceY + targetY) / 2;
    let crossesNode = false;
    if (right - left >= 64) {
      for (const node of state.nodeLookup.values()) {
        if (node.id === source || node.id === target) continue;
        const width = node.measured?.width ?? node.width ?? 200;
        const height = node.measured?.height ?? node.height ?? 80;
        const origin = node.internals.positionAbsolute;
        const x = origin.x - width / 2;
        const y = origin.y;
        const hitsX = x < right && x + width > left;
        const hitsY = sameRow
          ? y < lineY && y + height > lineY
          : y < bottom - 8 && y + height > top + 8;
        if (hitsX && hitsY) {
          crossesNode = true;
          break;
        }
      }
    }
    if (sameRow) return crossesNode;
    if (span > 480) return true;
    return crossesNode;
  });
  const jogX = useStore((state) => {
    const span = Math.max(targetX - sourceX, 48);
    const inset = Math.min(64, Math.max(32, span * 0.08));
    const nearTarget = targetX - inset;
    if (!blocked) return nearTarget;
    const crosses = (x: number) => {
      const top = Math.min(sourceY, targetY);
      const bottom = Math.max(sourceY, targetY);
      for (const node of state.nodeLookup.values()) {
        if (node.id === source || node.id === target) continue;
        const width = node.measured?.width ?? node.width ?? 200;
        const height = node.measured?.height ?? node.height ?? 80;
        const origin = node.internals.positionAbsolute;
        const left = origin.x - width / 2;
        if (
          x > left + 8 &&
          x < left + width - 8 &&
          origin.y < bottom - 8 &&
          origin.y + height > top + 8
        ) {
          return true;
        }
      }
      return false;
    };
    const nearSource = sourceX + inset;
    return crosses(nearTarget) && !crosses(nearSource)
      ? nearSource
      : nearTarget;
  });
  const elbow = blocked
    ? (() => {
        const points = [
          { x: sourceX, y: sourceY },
          { x: jogX, y: sourceY },
          { x: jogX, y: targetY },
          { x: targetX, y: targetY },
        ];
        const radius = 14;
        let path = `M${points[0].x},${points[0].y}`;
        for (let index = 1; index < points.length - 1; index += 1) {
          const prev = points[index - 1];
          const current = points[index];
          const next = points[index + 1];
          const inX = current.x - prev.x;
          const inY = current.y - prev.y;
          const outX = next.x - current.x;
          const outY = next.y - current.y;
          const inLen = Math.hypot(inX, inY) || 1;
          const outLen = Math.hypot(outX, outY) || 1;
          const trim = Math.min(radius, inLen / 2, outLen / 2);
          path += `L${current.x - (inX / inLen) * trim},${current.y - (inY / inLen) * trim}Q${current.x},${current.y} ${current.x + (outX / outLen) * trim},${current.y + (outY / outLen) * trim}`;
        }
        const last = points[points.length - 1];
        path += `L${last.x},${last.y}`;
        const alongTarget = Math.abs(jogX - sourceX) < Math.abs(jogX - targetX);
        return {
          path,
          labelX: alongTarget ? (jogX + targetX) / 2 : (sourceX + jogX) / 2,
          labelY: alongTarget ? targetY : sourceY,
        };
      })()
    : null;
  const orthogonal =
    !backward && !elbow && route === 'orthogonal'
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
    elbow?.path ?? orthogonal?.path ?? plain?.[0] ?? '',
  ];
  const labelX =
    backward?.labelX ?? elbow?.labelX ?? orthogonal?.labelX ?? plain?.[1] ?? 0;
  const labelY =
    backward?.labelY ?? elbow?.labelY ?? orthogonal?.labelY ?? plain?.[2] ?? 0;
  const selectedStyle = useMemo(() => {
    return selected
      ? { strokeWidth: 1, stroke: 'rgb(var(--accent-primary))' }
      : {};
  }, [selected]);

  const isTargetPlaceholder = useMemo(() => {
    return getOperatorTypeFromId(target) === Operator.Placeholder;
  }, [getOperatorTypeFromId, target]);

  const placeholderHighlightStyle = useMemo(() => {
    const isHighlighted = isTargetPlaceholder;
    return isHighlighted
      ? { strokeWidth: 2, stroke: 'rgb(var(--accent-primary))' }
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
          return { strokeWidth: 1, stroke: 'rgb(var(--accent-primary))' };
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
      ? 'url(#selected-marker)'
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
          className={cn('text-text-disabled')}
        />
      ))}

      {showDelete ? (
        <EdgeLabelRenderer>
          <div
            style={{
              position: 'absolute',
              transform: `translate(-50%, -50%) translate(${labelX}px,${labelY}px)`,
              fontSize: 12,
              pointerEvents: 'auto',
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
