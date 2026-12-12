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

import SvgIcon from '@/components/svg-icon';
import { TruncatedText } from '@/components/truncated-text';
import { Button } from '@/components/ui/button';
import {
  type ILoginChannel,
  useLoginChannels,
  useLoginWithChannel,
} from '@/hooks/use-login-request';
import { useCallback } from 'react';
import { useTranslation } from 'react-i18next';

function LoginChannelButton({ channel }: { channel: ILoginChannel }) {
  const { t } = useTranslation('translation', { keyPrefix: 'login' });
  const loginWithChannel = useLoginWithChannel();
  const handleClick = useCallback(() => {
    loginWithChannel(channel.channel);
  }, [loginWithChannel, channel.channel]);
  const label = t('signInWith', { name: channel.display_name });

  return (
    <Button
      variant="outline"
      className="w-full"
      data-testid={`auth-sso-${channel.channel}`}
      onClick={handleClick}
    >
      <SvgIcon name={channel.icon || 'sso'} width={20} height={20} />
      <TruncatedText as="span" className="min-w-0 truncate" tooltip={label}>
        {label}
      </TruncatedText>
    </Button>
  );
}

/** SSO buttons for every login channel the server has configured. */
export function LoginChannels() {
  const { channels } = useLoginChannels();

  if (channels.length === 0) {
    return null;
  }

  return (
    <div className="flex flex-col gap-3 mb-4">
      {channels.map((item) => (
        <LoginChannelButton key={item.channel} channel={item} />
      ))}
    </div>
  );
}
