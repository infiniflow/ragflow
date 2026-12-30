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

import { DynamicFormRef } from '@/components/dynamic-form';
import { RefObject } from 'react';
import { SoMarkSignIn } from '../somark-sign-in';
import { SoMarkUsageQuery } from '../somark-usage';
import { SoMarkCard } from '../use-somark-card';

interface SoMarkSectionProps {
  card: SoMarkCard;
  providerName: string;
  instanceName: string;
  formRef: RefObject<DynamicFormRef>;
}

/** Sign-in and usage on the saved card of a SoMark instance. */
export function SoMarkSection({
  card,
  providerName,
  instanceName,
  formRef,
}: SoMarkSectionProps) {
  if (!card.enabled) return null;
  // Usage belongs to an account, so it needs a credential.
  const hasAccount = ['sign_in', 'api_key'].includes(card.status?.method ?? '');
  return (
    <>
      <SoMarkSignIn
        providerName={providerName}
        instanceName={instanceName}
        formRef={formRef}
        method={card.method}
        onMethodChange={card.onMethodChange}
        disabled={card.saving}
        onSignedIn={card.onCredentialChange}
        status={card.status}
      />
      {hasAccount && (
        <SoMarkUsageQuery
          key={card.revision}
          providerName={providerName}
          instanceName={instanceName}
        />
      )}
    </>
  );
}
