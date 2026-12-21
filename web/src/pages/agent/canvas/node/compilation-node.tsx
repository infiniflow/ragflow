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

import { IRagNode } from '@/interfaces/database/agent';
import { NodeProps } from '@xyflow/react';
import { get } from 'lodash';
import { CompilationTemplateLabelCard, LLMLabelCard } from './card';
import { RagNode } from './index';

export function CompilationNode({ ...props }: NodeProps<IRagNode>) {
  const { data } = props;
  const groupId = get(data, 'form.compilation_template_group_id');
  const builtinCompilerId = get(data, 'form.builtin_compiler_id');
  const templateId = get(data, 'form.compilation_template_id');
  const llmId = get(data, 'form.llm_id');

  return (
    <RagNode {...props}>
      <section className="flex flex-col gap-2">
        <LLMLabelCard llmId={llmId}></LLMLabelCard>
        <CompilationTemplateLabelCard
          groupId={groupId}
          templateId={templateId}
          builtinCompilerId={builtinCompilerId}
        ></CompilationTemplateLabelCard>
      </section>
    </RagNode>
  );
}
