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

import { isEmpty } from 'lodash';
import { useEffect, useMemo } from 'react';
import { UseFormReturn } from 'react-hook-form';
import {
  AgentDialogueMode,
  BeginId,
  WebhookExecutionMode,
} from '../../constant';
import useGraphStore from '../../store';

export function useShowWebhookResponseStatus(form: UseFormReturn<any>) {
  const getNode = useGraphStore((state) => state.getNode);

  const formData = getNode(BeginId)?.data.form;

  const isWebhookMode = formData?.mode === AgentDialogueMode.Webhook;

  const showWebhookResponseStatus = useMemo(() => {
    return (
      isWebhookMode &&
      formData?.execution_mode === WebhookExecutionMode.Streaming
    );
  }, [formData?.execution_mode, isWebhookMode]);

  useEffect(() => {
    if (showWebhookResponseStatus && isEmpty(form.getValues('status'))) {
      form.setValue('status', 200, { shouldValidate: true, shouldDirty: true });
    }
  }, [form, showWebhookResponseStatus]);

  return { showWebhookResponseStatus, isWebhookMode };
}
