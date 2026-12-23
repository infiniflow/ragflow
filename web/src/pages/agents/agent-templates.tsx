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

import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import { useFetchAgentTemplates } from '@/hooks/use-agent-request';

import { CardContainer } from '@/components/card-container';
import { PageCloseButton } from '@/components/page-close-button';
import { SidebarPageFrame } from '@/components/sidebar-page-frame';
import { TruncatedText } from '@/components/truncated-text';
import { SearchInput } from '@/components/ui/input';
import { WorkflowTemplateCard } from '@/components/template-card';
import { AgentCategory, FlowType } from '@/constants/agent';
import { useClientSearch } from '@/hooks/use-client-search';
import { IFlowTemplate } from '@/interfaces/database/agent';
import { useCallback, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { CreateAgentDialog } from '@/components/agent-creation/create-agent-dialog';
import { useWorkflowTemplateCreator } from '@/components/agent-creation/hooks/use-workflow-template-creator';
import { resolveTemplateLanguage } from '@/utils/agent-template';
import { TemplateMenuItemKey, TemplateMenuItems } from './constant';
import { SideBar } from './template-sidebar';

export default function AgentTemplates() {
  const { data: list } = useFetchAgentTemplates();
  const { t, i18n } = useTranslation();
  const {
    creatingVisible,
    creatingLoading,
    selectedTemplate,
    showCreateDialog,
    hideCreatingModal,
    handleCreate,
  } = useWorkflowTemplateCreator();
  const [selectMenuItem, setSelectMenuItem] = useState<TemplateMenuItemKey>(
    TemplateMenuItemKey.Recommended,
  );

  const language = resolveTemplateLanguage(i18n.language);
  const selectedMenuItem =
    TemplateMenuItems.find((item) => item.key === selectMenuItem) ??
    TemplateMenuItems[0];
  const contentTitle = t(`flow.${selectedMenuItem.labelKey}`);

  const { navigateToAgents } = useNavigatePage();

  const handleClose = useCallback(() => {
    navigateToAgents();
  }, [navigateToAgents]);

  const handleSidebarChange = useCallback((keyword: TemplateMenuItemKey) => {
    setSelectMenuItem(keyword);
  }, []);

  const tempListFilter = useMemo(() => {
    const selectedCanvasType = selectMenuItem.toLocaleLowerCase();
    return list.filter((item) => {
      if (
        item.canvas_category &&
        item.canvas_category !== AgentCategory.AgentCanvas
      ) {
        return false;
      }
      if (Array.isArray(item.canvas_types) && item.canvas_types.length > 0) {
        return item.canvas_types.some(
          (canvasType) =>
            typeof canvasType === 'string' &&
            canvasType.toLocaleLowerCase() === selectedCanvasType,
        );
      }
      return item.canvas_type?.toLocaleLowerCase() === selectedCanvasType;
    });
  }, [selectMenuItem, list]);

  const templateSearchFields = useMemo(
    () => [(item: IFlowTemplate) => item.title[language]],
    [language],
  );
  const { filteredData, searchKeyword, handleSearchChange } =
    useClientSearch<IFlowTemplate>({
      data: tempListFilter,
      searchFields: templateSearchFields,
    });

  return (
    <>
      <SidebarPageFrame
        closeButton={<PageCloseButton onClick={handleClose} />}
        sidebar={
          <SideBar
            change={handleSidebarChange}
            selected={selectMenuItem}
          ></SideBar>
        }
      >
        <main className="flex h-full min-h-0 min-w-0 flex-1 flex-col">
          <header className="flex shrink-0 justify-center">
            <SearchInput
              value={searchKeyword}
              onChange={handleSearchChange}
              className="h-10 rounded-full"
              rootClassName="w-[400px] min-w-0 max-w-full"
              role="searchbox"
            />
          </header>

          <TruncatedText
            as="h2"
            className="mb-5 mt-8 min-w-0 truncate text-xl font-medium text-text-primary"
            tooltip={contentTitle}
          >
            {contentTitle}
          </TruncatedText>

          <CardContainer className="min-h-0 flex-1 overflow-auto sm:grid-cols-1 md:grid-cols-1 lg:grid-cols-2 xl:grid-cols-2 2xl:grid-cols-2">
            {filteredData.map((item) => (
              <WorkflowTemplateCard
                key={item.id}
                template={item}
                language={language}
                onUse={showCreateDialog}
              />
            ))}
          </CardContainer>
        </main>
      </SidebarPageFrame>

      {creatingVisible && (
        <CreateAgentDialog
          loading={creatingLoading}
          visible={creatingVisible}
          hideModal={hideCreatingModal}
          selectedType={FlowType.Agent}
          template={selectedTemplate}
          onOk={handleCreate}
        ></CreateAgentDialog>
      )}
    </>
  );
}
