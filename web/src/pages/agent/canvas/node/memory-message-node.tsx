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

import { BaseNode } from '@/interfaces/database/agent';
import { NodeProps, Position } from '@xyflow/react';
import get from 'lodash/get';
import { memo } from 'react';
import { useTranslation } from 'react-i18next';
import { NodeHandleId } from '../../constant';
import { MemoryMessageFormSchemaType } from '../../form/memory-message-form';
import { LabelCard } from './card';
import { CommonHandle } from './handle';
import { LeftHandleStyle, RightHandleStyle } from './handle-icon';
import NodeHeader from './node-header';
import { NodeWrapper } from './node-wrapper';

// MemoryMessage is the entry node of a memory pipeline: it reads the
// conversation of the memory task (not a document/upstream output) and turns it
// into compile windows. Its own form owns the window settings, and the node
// exposes both handles so it can feed the Compiler downstream.
function InnerMemoryMessageNode({
  id,
  data,
  isConnectable = true,
  selected,
}: NodeProps<BaseNode<MemoryMessageFormSchemaType>>) {
  const { t } = useTranslation();
  const windowChars = get(data, 'form.window_chars', 3000);
  const windowTurns = get(data, 'form.window_turns', 30);
  const windowGapMinutes = get(data, 'form.window_gap_minutes', 30);

  return (
    <NodeWrapper selected={selected} id={id}>
      <CommonHandle
        id={NodeHandleId.End}
        type="target"
        position={Position.Left}
        isConnectable={isConnectable}
        style={LeftHandleStyle}
        nodeId={id}
      ></CommonHandle>
      <CommonHandle
        type="source"
        position={Position.Right}
        isConnectable={isConnectable}
        id={NodeHandleId.Start}
        style={RightHandleStyle}
        nodeId={id}
        isConnectableEnd={false}
      ></CommonHandle>
      <NodeHeader id={id} name={data.name} label={data.label}></NodeHeader>
      <LabelCard className="flex flex-wrap gap-x-3 gap-y-1">
        <span>
          {t('flow.memoryWindowChars')}: {windowChars}
        </span>
        <span>
          {t('flow.memoryWindowTurns')}: {windowTurns}
        </span>
        <span>
          {t('flow.memoryWindowGapMinutes')}: {windowGapMinutes}
        </span>
      </LabelCard>
    </NodeWrapper>
  );
}

export const MemoryMessageNode = memo(InnerMemoryMessageNode);
