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

import { useFeatureFlags } from '@/hooks/use-system-request';
import { Ban } from 'lucide-react';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

export type DeploymentFeature = 'chatChannels' | 'dataSourceSync';

const FEATURE_COPY: Record<
  DeploymentFeature,
  { titleKey: string; descriptionKey: string }
> = {
  chatChannels: {
    titleKey: 'setting.chatChannelsDisabledTitle',
    descriptionKey: 'setting.chatChannelsDisabledDescription',
  },
  dataSourceSync: {
    titleKey: 'setting.dataSourceSyncDisabledTitle',
    descriptionKey: 'setting.dataSourceSyncDisabledDescription',
  },
};

export function FeatureGate({
  feature,
  children,
}: {
  feature: DeploymentFeature;
  children: ReactNode;
}) {
  const { t } = useTranslation();
  const { loading, chatChannelsEnabled, dataSourceSyncEnabled } =
    useFeatureFlags();

  if (loading) {
    return null;
  }

  const enabled =
    feature === 'chatChannels' ? chatChannelsEnabled : dataSourceSyncEnabled;

  if (enabled) {
    return <>{children}</>;
  }

  const { titleKey, descriptionKey } = FEATURE_COPY[feature];

  return (
    <div className="flex flex-1 items-center justify-center p-8">
      <div className="flex max-w-md flex-col items-center gap-3 rounded-xl border border-border-default bg-bg-card p-8 text-center">
        <div className="flex size-12 items-center justify-center rounded-full bg-bg-base text-text-secondary">
          <Ban className="size-6" />
        </div>
        <h2 className="text-lg font-semibold text-text-primary">
          {t(titleKey)}
        </h2>
        <p className="text-sm text-text-secondary break-words">
          {t(descriptionKey)}
        </p>
      </div>
    </div>
  );
}
