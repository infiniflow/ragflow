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

import message from '@/components/ui/message';
import { LlmKeys } from '@/hooks/use-llm-request';
import { SoMarkKeys } from '@/hooks/use-somark-request';
import { pollSoMarkSignIn, startSoMarkSignIn } from '@/services/somark-service';
import { useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';

export enum SoMarkSite {
  China = 'cn',
  Global = 'global',
}

/** The code of a failure on the server that may be over at the next poll. */
const ServerError = 500;
const MaxPollFailures = 3;

interface Waiting {
  code: string;
  url: string;
}

interface Outcome {
  status: 'approved' | 'denied' | 'expired' | 'failed';
  /** Why it failed, when the server says so. */
  message?: string;
  credential?: string;
  base_url?: string;
  project_name?: string;
}

const Problems = {
  denied: 'signInDenied',
  expired: 'signInExpired',
  failed: 'signInFailed',
};

const poll = async (flowId: string) => {
  try {
    return (await pollSoMarkSignIn({ flow_id: flowId })).data;
  } catch {
    return { code: ServerError };
  }
};

/** Polls until the user has decided. Returns nothing for an abandoned sign-in. */
async function waitForOutcome(
  flow: { flow_id: string; interval: number; expires_in: number },
  isCurrent: () => boolean,
): Promise<Outcome | undefined> {
  const deadline = Date.now() + flow.expires_in * 1000;
  let failures = 0;
  while (Date.now() <= deadline) {
    await new Promise((resolve) => setTimeout(resolve, flow.interval * 1000));
    if (!isCurrent()) return;
    const { code, data, message } = await poll(flow.flow_id);
    if (!isCurrent()) return;
    failures = code === 0 ? 0 : failures + 1;
    if (code === 0 && data.status !== 'pending') return data;
    if (code !== 0 && (code !== ServerError || failures >= MaxPollFailures)) {
      return { status: 'failed', message };
    }
  }
  return { status: 'expired' };
}

/** Opens SoMark's approval page in popup and waits for the outcome. */
async function requestApproval(
  payload: Parameters<typeof startSoMarkSignIn>[0],
  popup: Window | null,
  isCurrent: () => boolean,
  onWaiting: (waiting: Waiting) => void,
): Promise<Outcome | undefined> {
  const { data } = await startSoMarkSignIn(payload);
  // The user may have chosen another method while waiting.
  if (!isCurrent()) return;
  if (data.code !== 0) return { status: 'failed', message: data.message };
  const flow = data.data;
  if (popup) popup.location.href = flow.authorization_url;
  onWaiting({ code: flow.verification_code, url: flow.authorization_url });
  return waitForOutcome(flow, isCurrent);
}

interface SoMarkSignInOptions {
  providerName: string;
  /** Set for a saved instance: the server stores the sign-in on it. */
  instanceName?: string;
  setField: (name: string, value: string) => void;
  resetField: (name: string) => void;
  /** Called once a sign-in is stored on the saved instance. */
  onSignedIn?: () => void;
}

/** Browser sign-in to SoMark. One sign-in at a time is current. */
export function useSoMarkSignIn({
  providerName,
  instanceName,
  setField,
  resetField,
  onSignedIn,
}: SoMarkSignInOptions) {
  const { t } = useTranslation('translation', { keyPrefix: 'setting.somark' });
  const queryClient = useQueryClient();
  const [waiting, setWaiting] = useState<Waiting | null>(null);
  const [project, setProject] = useState<string | null>(null);
  // Bumped to abandon the running sign-in.
  const attempt = useRef(0);

  useEffect(
    () => () => {
      attempt.current += 1;
    },
    [],
  );

  const applyApproval = useCallback(
    (outcome: Outcome) => {
      setProject(outcome.project_name || '');
      setField('base_url', outcome.base_url ?? '');
      if (instanceName) {
        // The server has stored the sign-in: a key typed before it must not
        // replace it on the next save.
        resetField('api_key');
        queryClient.invalidateQueries({
          queryKey: LlmKeys.providerInstances(providerName),
        });
        // The instance may have another name than when the sign-in started.
        queryClient.invalidateQueries({
          queryKey: SoMarkKeys.authStatuses(providerName),
        });
        onSignedIn?.();
      } else {
        setField('api_key', outcome.credential ?? '');
      }
      message.success(t('signInApproved'));
    },
    [
      instanceName,
      onSignedIn,
      providerName,
      queryClient,
      resetField,
      setField,
      t,
    ],
  );

  const signIn = useCallback(
    async (site: SoMarkSite) => {
      // Opened before the request: a window opened later counts as a popup the
      // user did not ask for.
      const popup = window.open(
        '',
        'ragflow-somark-sign-in',
        'width=640,height=760',
      );
      if (popup) popup.opener = null;
      const current = ++attempt.current;
      const isCurrent = () => attempt.current === current;
      setProject(null);

      const payload = {
        site,
        page_origin: window.location.origin,
        provider_name: instanceName ? providerName : undefined,
        instance_name: instanceName,
      };
      const outcome = await requestApproval(
        payload,
        popup,
        isCurrent,
        setWaiting,
      ).catch((): Outcome => ({ status: 'failed' }));
      popup?.close();
      if (!outcome || !isCurrent()) return;
      setWaiting(null);
      if (outcome.status === 'approved') {
        applyApproval(outcome);
      } else {
        message.error(outcome.message || t(Problems[outcome.status]));
      }
    },
    [applyApproval, instanceName, providerName, t],
  );

  const abandon = useCallback(() => {
    attempt.current += 1;
    setWaiting(null);
    setProject(null);
  }, []);

  return { waiting, project, signIn, abandon };
}
