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
import { Settings, Trash2 } from 'lucide-react';
import {
  AddedIntegrationCard,
  IntegrationActionButton,
} from '../../components/added-integration-card';
import { useDataSourceInfo } from '../constant';
import { useDeleteDataSource } from '../hooks';
import { IDataSorceInfo, IDataSourceBase } from '../interface';
import { delSourceModal } from './delete-source-modal';

export type IAddedSourceCardProps = IDataSorceInfo & {
  list: IDataSourceBase[];
};
export const AddedSourceCard = (props: IAddedSourceCardProps) => {
  const { list, name, icon } = props;
  const { handleDelete } = useDeleteDataSource();
  const { navigateToDataSourceDetail } = useNavigatePage();
  const { dataSourceInfo } = useDataSourceInfo();
  const toDetail = (id: string) => {
    navigateToDataSourceDetail(id);
  };
  return (
    <AddedIntegrationCard
      icon={icon}
      name={name}
      items={list.map((item) => ({
        id: item.id,
        name: item.name,
        actions: (
          <>
            <IntegrationActionButton onClick={() => toDetail(item.id)}>
              <Settings size={14} />
            </IntegrationActionButton>
            <IntegrationActionButton
              danger
              onClick={() =>
                delSourceModal({
                  data: item,
                  dataSourceInfo: dataSourceInfo,
                  onOk: () => {
                    handleDelete(item);
                  },
                })
              }
            >
              <Trash2 size={14} />
            </IntegrationActionButton>
          </>
        ),
      }))}
    />
  );
};
