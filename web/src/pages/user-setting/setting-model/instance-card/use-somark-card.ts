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

import { LLMFactory } from '@/constants/llm';
import { SoMarkKeys, useSoMarkAuthStatus } from '@/hooks/use-somark-request';
import { useQueryClient } from '@tanstack/react-query';
import { useCallback, useState } from 'react';
import { SavedModeCardProps } from './interface';
import {
  SoMarkAuthMethod,
  savedSoMarkMethod,
  soMarkFields,
} from './somark-auth';

/** What the saved card of a SoMark instance adds to the card of any provider. */
export function useSoMarkCard({
  providerName,
  instanceName,
  canManage,
  formFields,
  handleSave,
}: Pick<
  SavedModeCardProps,
  'providerName' | 'instanceName' | 'canManage' | 'formFields' | 'handleSave'
>) {
  const enabled = providerName === LLMFactory.SoMark && canManage;
  const { data: status } = useSoMarkAuthStatus(
    providerName,
    instanceName,
    enabled,
  );
  const [chosenMethod, setChosenMethod] = useState<SoMarkAuthMethod>();
  const [saving, setSaving] = useState(false);
  // Counts the credentials of the instance: what one account showed is not left
  // on the card for the next.
  const [revision, setRevision] = useState(0);
  const queryClient = useQueryClient();
  // Until the user picks one, the card shows the method the instance uses.
  const method = chosenMethod ?? savedSoMarkMethod(status);

  const onCredentialChange = useCallback(
    () => setRevision((current) => current + 1),
    [],
  );

  // A save can change how the instance is authenticated: ask again after it.
  // Until then no other method can be chosen, as the save would undo that.
  const onSave = useCallback(async () => {
    if (!enabled) {
      await handleSave();
      return;
    }
    setSaving(true);
    try {
      if (!(await handleSave())) return;
      onCredentialChange();
      await queryClient.invalidateQueries({
        queryKey: SoMarkKeys.authStatus(providerName, instanceName),
      });
      setChosenMethod(undefined);
    } finally {
      setSaving(false);
    }
  }, [
    handleSave,
    enabled,
    onCredentialChange,
    queryClient,
    providerName,
    instanceName,
  ]);

  return {
    enabled,
    status,
    method,
    onMethodChange: setChosenMethod,
    saving,
    revision,
    onCredentialChange,
    fields: enabled ? soMarkFields(formFields, method) : formFields,
    onSave,
  };
}

export type SoMarkCard = ReturnType<typeof useSoMarkCard>;
