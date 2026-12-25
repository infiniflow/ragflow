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
  ImageStrategy,
  withPipelineImageDefaults,
} from '@/components/chunker-image-schema';
import { Operator } from '@/constants/agent';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { RAGFlowNodeType } from '@/interfaces/database/agent';
import { mergePipelineOperatorForm } from '@/utils/pipeline-operator';
import { memo, useCallback, useMemo } from 'react';
import { FieldErrors } from 'react-hook-form';
import PipelineOperatorForm from './pipeline-operator-form';

type PipelineOperatorTabsProps = {
  nodes: RAGFlowNodeType[];
  activeTab: string;
  onTabChange: (tab: string) => void;
  onOperatorValuesChange: (operatorId: string, values: any) => void;
  // Current values of the outer form's parser_config, keyed by operatorId.
  // The outer form is the single source of truth: Radix unmounts inactive
  // tabs, so a remounted operator form must initialize from these values —
  // not from the static node form built off the pipeline DSL — otherwise
  // unsaved edits are lost on tab switches.
  operatorValues?: Record<string, any>;
  // Validation errors from the outer form's parser_config, keyed by
  // operatorId; each entry is mirrored onto the operator form's fields.
  operatorFormErrors?: Record<string, FieldErrors | undefined>;
  // Dataset-side embeddings show a fixed set of parser file types; only the
  // canvas parser allows add/remove.
  fixedFileFormats?: boolean;
  readOnly?: boolean;
};

const PipelineOperatorTabs = ({
  nodes,
  activeTab,
  onTabChange,
  onOperatorValuesChange,
  operatorValues,
  operatorFormErrors,
  fixedFileFormats,
  readOnly = false,
}: PipelineOperatorTabsProps) => {
  const getOperatorId = useCallback((node: RAGFlowNodeType) => {
    return (
      (node.data as Record<string, any>)?.operatorId || node.data?.label || ''
    );
  }, []);

  const mergedNodes = useMemo(() => {
    if (!operatorValues) {
      return nodes;
    }
    return withPipelineImageDefaults(
      nodes.map((node) => {
        const operatorId = getOperatorId(node);
        const values = operatorValues[operatorId];
        if (!values || typeof values !== 'object') {
          return node;
        }
        return {
          ...node,
          data: {
            ...node.data,
            form: mergePipelineOperatorForm(
              node.data.label,
              node.data?.form,
              values,
            ),
          },
        };
      }),
    );
  }, [nodes, operatorValues, getOperatorId]);

  const getTabValue = useCallback(
    (node: RAGFlowNodeType, index: number) => {
      return getOperatorId(node) || String(index);
    },
    [getOperatorId],
  );

  const handleValuesChange = useCallback(
    (node: RAGFlowNodeType) => (values: any) => {
      // Omitting the key restores the template default, even on an inactive tab.
      const save = (target: RAGFlowNodeType, form: Record<string, any>) => {
        const id = getOperatorId(target);
        const template = nodes.find((n) => getOperatorId(n) === id);
        const reset =
          template?.data.form?.image_strategy === ImageStrategy.References &&
          form?.image_strategy === undefined;
        onOperatorValuesChange(
          id,
          reset ? { ...form, image_strategy: ImageStrategy.Standard } : form,
        );
      };
      save(node, values);
      if (node.data.label !== Operator.Parser) return;
      // Inactive tabs are unmounted. Clear a now-invalid saved strategy even
      // when the user saves directly from the parser tab.
      const updated = mergedNodes.map((n) =>
        n === node ? { ...n, data: { ...n.data, form: values } } : n,
      );
      withPipelineImageDefaults(updated).forEach((next, i) => {
        if (
          updated[i].data.form?.image_strategy &&
          !next.data.form?.image_strategy
        ) {
          save(next, next.data.form);
        }
      });
    },
    [getOperatorId, onOperatorValuesChange, mergedNodes, nodes],
  );

  return (
    <Tabs value={activeTab} onValueChange={onTabChange} className="w-full">
      <TabsList className="w-full justify-start">
        {mergedNodes.map((node, index) => {
          const tabValue = getTabValue(node, index);
          return (
            <TabsTrigger key={tabValue} value={tabValue}>
              {node.data?.name || node.data?.label || tabValue}
            </TabsTrigger>
          );
        })}
      </TabsList>
      {mergedNodes.map((node, index) => {
        const tabValue = getTabValue(node, index);
        return (
          <TabsContent key={tabValue} value={tabValue}>
            <fieldset disabled={readOnly} className="m-0 border-0 p-0">
              <PipelineOperatorForm
                node={node}
                onValuesChange={handleValuesChange(node)}
                externalErrors={operatorFormErrors?.[getOperatorId(node)]}
                fixedFileFormats={fixedFileFormats}
              />
            </fieldset>
          </TabsContent>
        );
      })}
    </Tabs>
  );
};

export default memo(PipelineOperatorTabs);
