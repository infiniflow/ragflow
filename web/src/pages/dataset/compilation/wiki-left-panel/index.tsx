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

import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { IArtifact } from '@/interfaces/database/dataset';
import { useTranslation } from 'react-i18next';

import { LeftPanelTab } from '../constants';
import { WikiGraphPanel } from './wiki-graph-panel';
import { WikiNavBar } from './wiki-nav-bar';

type WikiLeftPanelProps = {
  tab: LeftPanelTab;
  onTabChange: (value: string) => void;
  selectedArtifact: IArtifact | null;
  onSelectArtifact: (artifact: IArtifact) => void;
  onClearArtifact: () => void;
};

export function WikiLeftPanel({
  tab,
  onTabChange,
  selectedArtifact,
  onSelectArtifact,
  onClearArtifact,
}: WikiLeftPanelProps) {
  const { t } = useTranslation();

  return (
    <aside className="size-full min-w-0 flex flex-col p-5">
      <Tabs
        value={tab}
        onValueChange={onTabChange}
        className="w-full min-w-0 pb-5"
      >
        <TabsList className="grid w-full grid-cols-2">
          <TabsTrigger value={LeftPanelTab.Contents} className="min-w-0 px-2">
            <span className="min-w-0 truncate">
              {t('knowledgeCompilation.contents')}
            </span>
          </TabsTrigger>
          <TabsTrigger value={LeftPanelTab.Graph} className="min-w-0 px-2">
            <span className="min-w-0 truncate">
              {t('knowledgeCompilation.graph')}
            </span>
          </TabsTrigger>
        </TabsList>
      </Tabs>

      <div className="flex-1 min-h-0 relative">
        {tab === LeftPanelTab.Contents && (
          <WikiNavBar
            selectedArtifact={selectedArtifact}
            onSelectArtifact={onSelectArtifact}
          />
        )}
        {tab === LeftPanelTab.Graph && (
          <WikiGraphPanel
            selectedArtifact={selectedArtifact}
            onSelectArtifact={onSelectArtifact}
            onClearArtifact={onClearArtifact}
          />
        )}
      </div>
    </aside>
  );
}
