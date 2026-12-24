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

import { PillToggleGroup } from '@/components/pill-toggle-group';
import { IS_DESKTOP_BUILD } from '@/constants/build-target';
import { FlowType } from '@/constants/agent';
import { FlowTypeConfig } from '@/constants/flow-type';
import { useCallback, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { CompilationView } from './compilation-view';
import { PipelineView } from './pipeline-view';
import { WorkflowView } from './workflow-view';

export function Templates() {
  const { t } = useTranslation();
  const [activeTab, setActiveTab] = useState(FlowType.Compiler);

  const tabOptions = useMemo(
    () =>
      [
        FlowType.Compiler,
        FlowType.Flow,
        ...(IS_DESKTOP_BUILD ? [] : [FlowType.Agent]),
      ].map((flowType) => {
        const config = FlowTypeConfig[flowType];
        return {
          value: flowType,
          label: t(`flow.${config.labelKey}`),
          icon: <config.icon className="size-4" />,
        };
      }),
    [t],
  );

  const handleTabChange = useCallback((value: string) => {
    setActiveTab(value as FlowType);
  }, []);

  return (
    <section aria-labelledby="home-templates-title">
      <h2 id="home-templates-title" className="mb-5 text-2xl font-semibold">
        {t('home.templates')}
      </h2>
      <PillToggleGroup
        options={tabOptions}
        value={activeTab}
        onChange={handleTabChange}
        className="mb-6 gap-3"
      />
      {activeTab === FlowType.Compiler && <CompilationView />}
      {!IS_DESKTOP_BUILD && activeTab === FlowType.Agent && <WorkflowView />}
      {activeTab === FlowType.Flow && <PipelineView />}
    </section>
  );
}
