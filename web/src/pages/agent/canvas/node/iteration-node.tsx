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

import {
  IIterationNode,
  IIterationStartNode,
} from '@/interfaces/database/agent';
import { cn } from '@/lib/utils';
import { NodeProps, NodeResizeControl, Position } from '@xyflow/react';
import { memo } from 'react';
import { NodeHandleId, Operator } from '../../constant';
import { useCanvasReadonly } from '../../context';
import OperatorIcon from '@/components/operator-icon';
import { CommonHandle, LeftEndHandle } from './handle';
import NodeHeader from './node-header';
import { NodeWrapper } from './node-wrapper';
import { ResizeIcon, controlStyle } from './resize-icon';
import { ToolBar } from './toolbar';

export function InnerIterationNode({
  id,
  data,
  isConnectable = true,
  selected,
}: NodeProps<IIterationNode>) {
  const readOnly = useCanvasReadonly();

  return (
    <ToolBar selected={selected} id={id} label={data.label} showRun={false}>
      <section
        className={cn(
          'h-full bg-transparent rounded-b-4xl group border border-border-button border-t-0',
          {
            ['border-x border-accent-primary']: selected,
          },
        )}
      >
        {!readOnly && (
          <NodeResizeControl
            style={{ ...controlStyle, pointerEvents: 'auto' }}
            minWidth={100}
            minHeight={50}
          >
            <ResizeIcon />
          </NodeResizeControl>
        )}
        <LeftEndHandle className="!pointer-events-auto"></LeftEndHandle>
        <CommonHandle
          id={NodeHandleId.Start}
          type="source"
          position={Position.Right}
          isConnectable={isConnectable}
          nodeId={id}
          className="!pointer-events-auto"
        ></CommonHandle>
        <NodeHeader
          id={id}
          name={data.name}
          label={data.label}
          wrapperClassName={cn(
            'pointer-events-auto bg-background-header-bar p-2 rounded-t-4xl absolute w-full top-[-38px] left-[-0.3px] border-x border-t border-border-button',
            {
              ['border-x border-t border-accent-primary']: selected,
            },
          )}
        ></NodeHeader>
      </section>
    </ToolBar>
  );
}

export function InnerIterationStartNode({
  isConnectable = true,
  id,
  selected,
}: NodeProps<IIterationStartNode>) {
  return (
    <NodeWrapper className="w-20" selected={selected}>
      <CommonHandle
        type="source"
        position={Position.Right}
        isConnectable={isConnectable}
        isConnectableEnd={false}
        id={NodeHandleId.Start}
        nodeId={id}
      ></CommonHandle>
      <div>
        <OperatorIcon name={Operator.Begin}></OperatorIcon>
      </div>
    </NodeWrapper>
  );
}

export const IterationStartNode = memo(InnerIterationStartNode);

export const IterationNode = memo(InnerIterationNode);
