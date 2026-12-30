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
import { Button } from '@/components/ui/button';
import { SoMarkAuthStatus } from '@/hooks/use-somark-request';
import { cn } from '@/lib/utils';
import dayjs from 'dayjs';
import { FileText, KeyRound, LogIn, LucideIcon } from 'lucide-react';
import { FC, RefObject, useCallback, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { SAVED_CREDENTIAL_MASK } from './saved-credential-input';
import {
  SoMarkAuthMethod,
  SoMarkOxrBaseUrl,
  SoMarkSessionPrefix,
  isSoMarkOxrUrl,
} from './somark-auth';
import { SoMarkSite, useSoMarkSignIn } from './use-somark-sign-in';

type FormRef = RefObject<DynamicFormRef | null>;

const useSoMarkTranslation = () =>
  useTranslation('translation', { keyPrefix: 'setting.somark' });

interface SoMarkSignInProps {
  providerName: string;
  /** Set for a saved instance: the server stores the sign-in on it. */
  instanceName?: string;
  formRef: FormRef;
  /** The chosen method, for a card that also offers the other methods. */
  method?: SoMarkAuthMethod;
  /** Leave out to offer sign-in only. */
  onMethodChange?: (method: SoMarkAuthMethod) => void;
  /** How the saved instance is authenticated now. */
  status?: SoMarkAuthStatus;
  /** Whether the method cannot be changed now. */
  disabled?: boolean;
  /** Called once a sign-in is stored on the saved instance. */
  onSignedIn?: () => void;
}

/** Reads and writes the card's form, which renders after this component. */
function useCardForm(formRef: FormRef) {
  const getField = useCallback(
    (name: string): string => formRef.current?.getValues(name) ?? '',
    [formRef],
  );
  const setField = useCallback(
    (name: string, value: string) => {
      const form = (formRef.current as any)?.form;
      form?.setValue(name, value, { shouldDirty: true, shouldValidate: true });
    },
    [formRef],
  );
  const resetField = useCallback(
    (name: string) => {
      (formRef.current as any)?.form?.resetField?.(name);
    },
    [formRef],
  );
  return { getField, setField, resetField };
}

type CardForm = ReturnType<typeof useCardForm>;

/** Moves the form to the OXR Free API and back. */
function useOxrFields(
  { getField, setField }: CardForm,
  /** Whether the OXR Free API is saved, which deletes the saved key. */
  isSaved: boolean,
) {
  // The fields as they were before the OXR Free API replaced them.
  const before = useRef<Record<string, string> | null>(null);

  const enterOxr = useCallback(() => {
    const baseUrl = getField('base_url');
    if (!isSoMarkOxrUrl(baseUrl)) {
      before.current = { api_key: getField('api_key'), base_url: baseUrl };
      setField('base_url', SoMarkOxrBaseUrl);
    }
    setField('api_key', '');
  }, [getField, setField]);

  const leaveOxr = useCallback(() => {
    Object.entries(before.current ?? {}).forEach(([name, value]) => {
      // The mask stands for the saved key, and is no key itself.
      const isDeleted = isSaved && value === SAVED_CREDENTIAL_MASK;
      setField(name, isDeleted ? '' : value);
    });
    before.current = null;
  }, [isSaved, setField]);

  return { enterOxr, leaveOxr };
}

const StatusLabels = {
  sign_in: 'statusSignIn',
  api_key: 'statusApiKey',
  oxr: 'statusOxr',
  none: 'statusNone',
};

/** How the saved instance is authenticated, and what the next save replaces. */
const StatusPanel: FC<{
  status: SoMarkAuthStatus;
  method?: SoMarkAuthMethod;
}> = ({ status, method }) => {
  const { t } = useSoMarkTranslation();
  const signedIn = status.method === 'sign_in';
  const expired = signedIn && !status.expires_at;
  const broken = expired || status.method === 'none';

  return (
    <div
      className="flex flex-col gap-1 rounded-lg border border-border-button bg-bg-input px-3 py-2"
      data-testid="somark-auth-status"
    >
      <div className="flex items-center gap-2 text-sm text-text-primary">
        <span
          className={cn(
            'size-2 shrink-0 rounded-full',
            broken ? 'bg-state-error' : 'bg-state-success',
          )}
        />
        {t(StatusLabels[status.method])}
      </div>
      {signedIn && (
        <p className="text-xs text-text-secondary break-words">
          {expired
            ? t('statusExpired')
            : t('statusDetail', {
                project: status.project_name,
                site: new URL(status.base_url ?? '').host,
                date: dayjs.unix(status.expires_at!).format('YYYY-MM-DD'),
              })}
        </p>
      )}
      {signedIn && method === SoMarkAuthMethod.ApiKey && (
        <p className="text-xs text-text-secondary">{t('replaceSignIn')}</p>
      )}
      {status.method !== 'oxr' && method === SoMarkAuthMethod.Oxr && (
        <p className="text-xs text-text-secondary">{t('replaceByOxr')}</p>
      )}
    </div>
  );
};

const MethodButton: FC<{
  icon: LucideIcon;
  label: string;
  chosen: boolean;
  disabled?: boolean;
  onClick: () => void;
}> = ({ icon: Icon, label, chosen, disabled, onClick }) => (
  <Button
    type="button"
    variant={chosen ? 'default' : 'outline'}
    className="flex-1"
    aria-pressed={chosen}
    disabled={disabled}
    onClick={onClick}
  >
    <Icon size={14} />
    {label}
  </Button>
);

const SitePicker: FC<{ onPick: (site: SoMarkSite) => void }> = ({ onPick }) => {
  const { t } = useSoMarkTranslation();
  return (
    <div className="flex flex-col gap-2">
      <span className="text-sm text-text-secondary">{t('signInSite')}</span>
      <div className="flex gap-2">
        <Button
          type="button"
          variant="secondary"
          className="flex-1"
          onClick={() => onPick(SoMarkSite.China)}
        >
          {t('siteChina')}
        </Button>
        <Button
          type="button"
          variant="secondary"
          className="flex-1"
          onClick={() => onPick(SoMarkSite.Global)}
        >
          {t('siteGlobal')}
        </Button>
      </div>
    </div>
  );
};

const WaitingHint: FC<{ code: string; url: string }> = ({ code, url }) => {
  const { t } = useSoMarkTranslation();
  return (
    <p className="text-sm text-text-secondary">
      {t('signInWaiting', { code })}{' '}
      <a
        href={url}
        target="_blank"
        rel="noopener noreferrer"
        className="underline"
      >
        {t('signInOpenPage')}
      </a>
    </p>
  );
};

/**
 * How the SoMark provider card gets its credential: browser sign-in, an API
 * Key, or none at all with the OXR Free API. Sign-in asks for the site, opens
 * SoMark's approval page in a popup and polls until the user has decided. A new
 * instance gets the returned credential in its form; a saved one is updated by
 * the server.
 */
export const SoMarkSignIn: FC<SoMarkSignInProps> = ({
  providerName,
  instanceName,
  formRef,
  method,
  onMethodChange,
  status,
  disabled,
  onSignedIn,
}) => {
  const { t } = useSoMarkTranslation();
  const form = useCardForm(formRef);
  const { getField, setField, resetField } = form;
  const { enterOxr, leaveOxr } = useOxrFields(form, status?.method === 'oxr');
  const { waiting, project, signIn, abandon } = useSoMarkSignIn({
    providerName,
    instanceName,
    setField,
    resetField,
    onSignedIn,
  });
  const [choosingSite, setChoosingSite] = useState(false);

  const chooseSignIn = useCallback(() => {
    leaveOxr();
    setChoosingSite(true);
    onMethodChange?.(SoMarkAuthMethod.SignIn);
  }, [leaveOxr, onMethodChange]);

  const chooseApiKey = useCallback(() => {
    abandon();
    setChoosingSite(false);
    leaveOxr();
    // A sign-in credential is not a key the user can edit.
    if (getField('api_key').startsWith(SoMarkSessionPrefix)) {
      setField('api_key', '');
    }
    // An instance saved with the OXR Free API has no address to go back to.
    if (isSoMarkOxrUrl(getField('base_url'))) {
      setField('base_url', '');
    }
    onMethodChange?.(SoMarkAuthMethod.ApiKey);
  }, [abandon, getField, leaveOxr, onMethodChange, setField]);

  const chooseOxr = useCallback(() => {
    abandon();
    setChoosingSite(false);
    enterOxr();
    onMethodChange?.(SoMarkAuthMethod.Oxr);
  }, [abandon, enterOxr, onMethodChange]);

  const signingIn =
    choosingSite && (!onMethodChange || method === SoMarkAuthMethod.SignIn);

  return (
    <div className="flex flex-col gap-3">
      {status && <StatusPanel status={status} method={method} />}

      <div className="flex gap-2">
        <MethodButton
          icon={LogIn}
          label={t(status?.method === 'sign_in' ? 'signInAgain' : 'signIn')}
          chosen={signingIn}
          disabled={disabled}
          onClick={chooseSignIn}
        />
        {onMethodChange && (
          <>
            <MethodButton
              icon={KeyRound}
              label={t('useApiKey')}
              chosen={method === SoMarkAuthMethod.ApiKey}
              disabled={disabled}
              onClick={chooseApiKey}
            />
            <MethodButton
              icon={FileText}
              label={t('useOxr')}
              chosen={method === SoMarkAuthMethod.Oxr}
              disabled={disabled}
              onClick={chooseOxr}
            />
          </>
        )}
      </div>

      {method === SoMarkAuthMethod.Oxr && (
        <p className="text-sm text-text-secondary">{t('oxrLimits')}</p>
      )}
      {signingIn && <SitePicker onPick={signIn} />}
      {project !== null && (
        <p className="text-sm text-text-secondary break-words">
          {t('signInProject', { project })}
        </p>
      )}
      {waiting && <WaitingHint code={waiting.code} url={waiting.url} />}
    </div>
  );
};

export default SoMarkSignIn;
