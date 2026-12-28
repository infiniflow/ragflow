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

import { RAGFlowNodeType } from '@/interfaces/database/agent';
import { isEmpty } from 'lodash';
import { useMemo } from 'react';
import { initialCodeValues } from '../../constant';
import { buildDefaultCodeOutput, deserializeCodeOutputContract } from './utils';

function convertToArray(args: Record<string, string>) {
  return Object.entries(args).map(([key, value]) => ({
    name: key,
    type: value,
  }));
}

export function useValues(node?: RAGFlowNodeType) {
  const valueState = useMemo(() => {
    const formData = node?.data?.form;

    if (isEmpty(formData)) {
      return {
        values: {
          ...initialCodeValues,
          arguments: convertToArray(initialCodeValues.arguments),
          output: buildDefaultCodeOutput(),
        },
        legacyOutputs: [],
      };
    }

    const { contract, legacyOutputs } = deserializeCodeOutputContract(formData);

    return {
      values: {
        ...formData,
        arguments: convertToArray(formData.arguments),
        output: contract ?? buildDefaultCodeOutput(),
      },
      legacyOutputs,
    };
  }, [node?.data?.form]);

  return valueState;
}
