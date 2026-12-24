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
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { FlowTypeConfig } from '@/constants/flow-type';
import { IFlowTemplate } from '@/interfaces/database/agent';
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { CreateAgentForm, CreateAgentFormProps } from './create-agent-form';
import {
  collectUnboundRetrievalBindings,
  countUnboundModel,
} from './template-retrieval-binding';

type CreateAgentDialogProps = CreateAgentFormProps & {
  template?: IFlowTemplate;
};

export function CreateAgentDialog({
  hideModal,
  onOk,
  loading,
  selectedType,
  template,
}: CreateAgentDialogProps) {
  const { t } = useTranslation();

  const retrievalBindings = useMemo(
    () =>
      template ? collectUnboundRetrievalBindings(template.dsl) : undefined,
    [template],
  );
  const modelBindings = useMemo(
    () => (template ? countUnboundModel(template.dsl) : undefined),
    [template],
  );

  const dialogTitle = t(`flow.${FlowTypeConfig[selectedType].createTitleKey}`);
  const DialogIcon = FlowTypeConfig[selectedType].icon;

  return (
    <Dialog open onOpenChange={hideModal}>
      <DialogContent data-testid="agent-create-modal" className="max-w-[800px]">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <DialogIcon className="size-5" />
            {dialogTitle}
          </DialogTitle>
          <DialogDescription className="sr-only">
            {t('flow.createDialogDescription')}
          </DialogDescription>
        </DialogHeader>
        <CreateAgentForm
          hideModal={hideModal}
          onOk={onOk}
          loading={loading}
          selectedType={selectedType}
          retrievalBindings={retrievalBindings}
          modelBindings={modelBindings}
        ></CreateAgentForm>
      </DialogContent>
    </Dialog>
  );
}
