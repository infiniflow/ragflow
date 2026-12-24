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

import ListFilterBar from '@/components/list-filter-bar';
import { CardContent, CardHeader } from '@/components/ui/card';
import { t } from 'i18next';
import {
  useConsolidationAction,
  useFetchMemoryMessageList,
  useResetConsolidation,
} from './hook';
import { MemoryTable } from './message-table';
import { ObservationPanel } from './observation-panel';
import { useFetchMemoryBaseConfiguration } from '../hooks/use-memory-setting';
import { useCanWriteMemoryRole } from '@/ee/pages/memories/memory-dropdown-guard';
import { formatDate } from '@/utils/date';

export default function MemoryMessage() {
  const { data: memory } = useFetchMemoryBaseConfiguration();
  const hasRoleWrite = useCanWriteMemoryRole(memory?.tenant_id ?? '');
  const { searchString, data, pagination, handleInputChange, setPagination } =
    useFetchMemoryMessageList();
  const { handleConsolidate, consolidating } = useConsolidationAction();
  const { handleResetConsolidation, resetting } = useResetConsolidation();
  return (
    <>
      <CardHeader as="header" className="p-5 space-y-0 shrink-0">
        <ListFilterBar
          className="items-end"
          title={t('header.dataset')}
          onSearchChange={handleInputChange}
          searchString={searchString}
          leftPanel={
            <div className="items-start">
              <div className="pb-1">{t('memory.sideBar.messages')}</div>
              <div className="text-text-secondary text-sm font-normal">
                {t('memory.messages.messageDescription')}
              </div>
            </div>
          }
        ></ListFilterBar>
      </CardHeader>
      <CardContent className="px-5 py-0 flex-1 min-h-0 flex flex-col">
        <ObservationPanel
          observations={data?.observations ?? []}
          consolidation={data?.consolidation}
          canWrite={hasRoleWrite}
          consolidating={consolidating}
          resetting={resetting}
          onConsolidate={() => {
            handleConsolidate();
          }}
          onRetryFailed={() => {
            handleResetConsolidation();
          }}
        />
        <MemoryTable
          messages={data?.messages?.message_list ?? []}
          pagination={pagination}
          setPagination={setPagination}
          total={data?.messages?.total_count ?? 0}
          operatorPermission={memory?.operator_permission ?? 0}
          hasRoleWrite={hasRoleWrite}
          createTime={formatDate(memory?.create_time)}
        ></MemoryTable>
      </CardContent>
    </>
  );
}
