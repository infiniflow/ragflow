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

import { withChunkerImageDefaults } from '@/components/chunker-image-schema';
import { Button } from '@/components/ui/button';
import { EnterpriseOperatorForm } from '@/ee/pages/agent/form/enterprise-operator-form';
import { ParserFormContent } from '@/ee/components/pipeline-operator-content';
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet';
import { useTranslate } from '@/hooks/common-hooks';
import { IModalProps } from '@/interfaces/common';
import { RAGFlowNodeType } from '@/interfaces/database/agent';
import { cn } from '@/lib/utils';
import { lowerFirst } from 'lodash';
import { ArrowUpRight, CirclePlay, X } from 'lucide-react';
import { MouseEventHandler } from 'react';
import { Operator } from '../constant';
import { AgentFormContext } from '../context';
import { RunTooltip } from '../flow-tooltip';
import { useIsMcp } from '../hooks/use-is-mcp';
import OperatorIcon from '@/components/operator-icon';
import useGraphStore from '../store';
import { needsSingleStepDebugging } from '../utils';
import { FormConfigMap } from './form-config-map';
import SingleDebugSheet from './single-debug-sheet';
import { TitleInput } from './title-input';

interface IProps {
  node?: RAGFlowNodeType;
  singleDebugDrawerVisible: IModalProps<any>['visible'];
  hideSingleDebugDrawer: IModalProps<any>['hideModal'];
  showSingleDebugDrawer: IModalProps<any>['showModal'];
  chatVisible: boolean;
  readOnly?: boolean;
}

const SandboxQuickstartUrl =
  'https://github.com/infiniflow/ragflow/blob/main/docs/administrator/configurations/sandbox_quickstart.md';

const openSandboxQuickstart: MouseEventHandler<HTMLButtonElement> = (e) => {
  e.stopPropagation();
  window.open(SandboxQuickstartUrl, '_blank', 'noopener,noreferrer');
};

const FormSheet = ({
  visible,
  hideModal,
  node,
  singleDebugDrawerVisible,
  chatVisible,
  hideSingleDebugDrawer,
  showSingleDebugDrawer,
  readOnly = false,
}: IModalProps<any> & IProps) => {
  const operatorName: Operator = node?.data.label as Operator;
  const { clickedToolId, getAgentToolById, nodes, edges } = useGraphStore();

  const formNode = withChunkerImageDefaults(node, nodes, edges);
  const currentFormMap = FormConfigMap[operatorName];
  const OperatorForm = currentFormMap?.component ?? EnterpriseOperatorForm;
  const isMcp = useIsMcp(operatorName);
  const { t } = useTranslate('flow');
  const { component_name: toolComponentName } = (getAgentToolById(
    clickedToolId,
  ) ?? {}) as {
    component_name: Operator;
    name: string;
    id: string;
  };

  return (
    <Sheet open={visible} modal={false}>
      <SheetContent
        className={cn('top-20 p-0 flex flex-col pb-20 gap-0', {
          'right-[clamp(0px,34%,620px)]': chatVisible,
        })}
        closeIcon={false}
      >
        <SheetHeader>
          <SheetTitle className="hidden"></SheetTitle>
          <section className="flex-col border-b pt-2 pb-4 px-5">
            <div className="flex items-center gap-2 pb-3">
              <OperatorIcon
                name={toolComponentName || operatorName}
              ></OperatorIcon>
              <TitleInput node={node} readOnly={readOnly}></TitleInput>
              {/* Single-step debugging saves the graph before running, so it
                  must stay hidden on a read-only canvas. */}
              {!readOnly && needsSingleStepDebugging(operatorName) && (
                <RunTooltip>
                  <Button
                    variant="ghost"
                    size="icon"
                    className="size-6 !p-0 bg-transparent"
                    onClick={showSingleDebugDrawer}
                  >
                    <CirclePlay className="size-3.5 cursor-pointer" />
                  </Button>
                </RunTooltip>
              )}

              <Button
                variant="ghost"
                size="icon"
                className="size-6 !p-0 bg-transparent"
                onClick={hideModal}
              >
                <X className="size-3.5 cursor-pointer" />
              </Button>
            </div>

            {!isMcp && (
              <p className="text-text-secondary">
                {t(
                  `${lowerFirst(operatorName === Operator.Tool ? toolComponentName : operatorName)}Description`,
                )}
                {operatorName === Operator.Code && (
                  <Button
                    variant="ghost"
                    size="icon"
                    className="ml-1 inline-flex size-5 !p-0 align-middle bg-transparent"
                    type="button"
                    onClick={openSandboxQuickstart}
                  >
                    <ArrowUpRight className="size-4 cursor-pointer text-text-secondary" />
                  </Button>
                )}
              </p>
            )}
          </section>
        </SheetHeader>

        <section className="pt-4 overflow-auto flex-1">
          {visible && (
            // fieldset disabled natively covers every button-type control
            // (input, select trigger, switch, checkbox, segmented, buttons);
            // pointer-events-none additionally blocks mouse interaction with
            // non-native controls like the Radix slider. min-w-0 overrides the
            // fieldset's default min-width: min-content so the sheet keeps its
            // horizontal layout. Store write-back is separately gated in
            // useWatchFormChange, so no change can leave the local form state.
            <fieldset
              disabled={readOnly || undefined}
              className={cn('border-0 p-0 m-0 min-w-0', {
                'pointer-events-none': readOnly,
              })}
            >
              <AgentFormContext.Provider value={node}>
                <ParserFormContent node={node}>
                  <OperatorForm
                    node={formNode}
                    key={
                      formNode?.data.form?.image_strategy === undefined
                        ? node?.id
                        : node?.id + '-images'
                    }
                  ></OperatorForm>
                </ParserFormContent>
              </AgentFormContext.Provider>
            </fieldset>
          )}
        </section>
      </SheetContent>
      {singleDebugDrawerVisible && (
        <SingleDebugSheet
          visible={singleDebugDrawerVisible}
          hideModal={hideSingleDebugDrawer}
          componentId={node?.id}
        ></SingleDebugSheet>
      )}
    </Sheet>
  );
};

export default FormSheet;
