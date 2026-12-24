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
import { useExportAgentLog } from '@/hooks/use-agent-request';
import { IAgentLogResponse } from '@/interfaces/database/agent';
import { formatDate } from '@/utils/date';
import { downloadFileFromBlob } from '@/utils/file-util';
import { useTranslation } from 'react-i18next';
import { useParams } from 'react-router';

interface ISearchParams {
  keywords?: string;
  from_date?: Date;
  to_date?: Date;
  orderby?: string;
  desc?: boolean;
  page?: number;
  page_size?: number;
}

export const useExportAgentLogToCSV = () => {
  const { t } = useTranslation();
  const { id: canvasId } = useParams();
  const { exportLogs, loading } = useExportAgentLog();

  const formatConversation = (item: IAgentLogResponse): string => {
    if (!item.message?.length) {
      return '';
    }

    const lines = item.message.map((msg) => {
      const role =
        msg.role === 'assistant' ? t('flow.assistant') : t('flow.user');
      return `${role}: ${msg.content ?? ''}`;
    });

    return lines.join('\n');
  };

  const convertToCSV = (data: IAgentLogResponse[]) => {
    const headers = [
      t('flow.id'),
      t('flow.userId'),
      t('flow.logTitle'),
      t('flow.conversationDetail'),
      t('flow.state'),
      t('flow.number'),
      t('flow.latestDate'),
      t('flow.createDate'),
      t('flow.version.version'),
    ];

    const rows = data.map((item) => [
      item.id,
      item.user_id,
      item.name,
      formatConversation(item),
      item.errors ? t('flow.failed') : t('flow.success'),
      item.round,
      formatDate(item.update_time),
      formatDate(item.create_time),
      item.version_title,
    ]);

    const csvContent = [
      headers.join(','),
      ...rows.map((row) =>
        row.map((cell) => `"${String(cell).replace(/"/g, '""')}"`).join(','),
      ),
    ].join('\n');

    return csvContent;
  };

  const handleExport = async (searchParams: ISearchParams) => {
    const allData = await exportLogs({
      keywords: searchParams.keywords,
      from_date: searchParams.from_date,
      to_date: searchParams.to_date,
      orderby: searchParams.orderby,
      desc: searchParams.desc,
      page: searchParams.page,
      page_size: searchParams.page_size,
    });

    if (allData.length === 0) {
      console.log('No data to export', allData);
      message.warning(t('flow.noDataToExport'));
      return;
    }

    const csvContent = convertToCSV(allData);
    // Add BOM for Excel to correctly display UTF-8
    const BOM = '\uFEFF';
    const blob = new Blob([BOM + csvContent], {
      type: 'text/csv;charset=utf-8;',
    });
    downloadFileFromBlob(
      blob,
      `agent-logs-${canvasId}-${new Date().toISOString().split('T')[0]}.csv`,
    );
  };

  return { handleExport, loading };
};
