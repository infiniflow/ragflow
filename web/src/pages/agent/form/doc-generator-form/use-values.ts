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

import { type Node } from '@xyflow/react';
import { useMemo } from 'react';
import { DocGeneratorOutputFormat } from '../../constant/doc-generator';
import { initialDocGeneratorValues } from '../../constant';

export const useValues = (node?: Node) => {
  const values = useMemo(() => {
    const nextValues = {
      ...initialDocGeneratorValues,
      ...(node?.data.form ?? {}),
    };

    return {
      ...nextValues,
      output_format: (
        Object.values(DocGeneratorOutputFormat) as string[]
      ).includes(nextValues.output_format)
        ? nextValues.output_format
        : initialDocGeneratorValues.output_format,
      font_size: Math.max(12, Number(nextValues.font_size) || 12),
      outputs: initialDocGeneratorValues.outputs,
    };
  }, [node?.data.form]);

  return values;
};
