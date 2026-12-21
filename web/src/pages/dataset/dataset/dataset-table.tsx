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

'use client';

import {
  ColumnFiltersState,
  SortingState,
  VisibilityState,
  flexRender,
  getCoreRowModel,
  getFilteredRowModel,
  getPaginationRowModel,
  getSortedRowModel,
  useReactTable,
} from '@tanstack/react-table';
import * as React from 'react';

import { EmptyType } from '@/components/empty/constant';
import Empty from '@/components/empty/empty';
import { RenameDialog } from '@/components/rename-dialog';
import { RAGFlowPagination } from '@/components/ui/ragflow-pagination';
import {
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { IDocumentInfo } from '@/interfaces/database/document';
import { UseRowSelectionType } from '@/hooks/logic-hooks/use-row-selection';
import {
  useFetchDocumentList,
  useGetDocumentFilter,
} from '@/hooks/use-document-request';
import dayjs from 'dayjs';
import { pick } from 'lodash';
import { useMemo } from 'react';
import { PaginatedTableLayout } from '@/components/paginated-table-layout';
import { ResourceMetadata } from '@/components/resource-metadata';
import { ReactNode } from 'react';
import { ShowManageMetadataModalProps } from '../components/metedata/interface';
import { hasManagePermissionPermission } from '@/ee/utils/permission-util';
import ProcessLogModal from '../process-log-modal';
import { DocumentInfoSheet } from './document-info-sheet';
import {
  ChangeParserDialog,
  ReparseConfirmDialog,
} from './change-parser-dialog';
import { useShowLog } from './hooks';
import { useChangeDocumentParser } from './use-change-document-parser';
import { useDatasetTableColumns } from './use-dataset-table-columns';
import { hasEditPermission } from '@/ee/utils/permission-util';
import { useRenameDocument } from './use-rename-document';
import { useKnowledgeBaseContext } from '../contexts/knowledge-base-context';
import { formatBytes } from '@/utils/file-util';
import { useTranslation } from 'react-i18next';

function formatDatasetCreateTime(createTime?: number) {
  if (!createTime) {
    return '';
  }
  return dayjs(createTime).format('YYYY-MM-DD HH:mm:ss');
}

export type DatasetTableProps = Pick<
  ReturnType<typeof useFetchDocumentList>,
  'documents' | 'setPagination' | 'pagination' | 'loading'
> &
  Pick<UseRowSelectionType, 'rowSelection' | 'setRowSelection'> & {
    showManageMetadataModal: (config: ShowManageMetadataModalProps) => void;
    bulkOperateBar?: ReactNode;
    // Folders of the current level, rendered as the first rows so the dataset
    // browses like the file manager instead of a flat list with a bar on top.
    folders?: { name: string; path: string; total: number }[];
    onEnterFolder?: (path: string) => void;
  };

export function DatasetTable({
  documents,
  pagination,
  setPagination,
  rowSelection,
  setRowSelection,
  showManageMetadataModal,
  bulkOperateBar,
  folders,
  onEnterFolder,
}: DatasetTableProps) {
  const { t } = useTranslation();
  const { knowledgeBase } = useKnowledgeBaseContext();
  const { parsingCount, pendingCount } = useGetDocumentFilter();
  const [sorting, setSorting] = React.useState<SortingState>([]);
  const [columnFilters, setColumnFilters] = React.useState<ColumnFiltersState>(
    [],
  );
  const [columnVisibility, setColumnVisibility] =
    React.useState<VisibilityState>({});

  const {
    changeParserLoading,
    onChangeParserOk,
    changeParserVisible,
    hideChangeParserModal,
    showChangeParserModal,
    changeParserRecord,
    reparseVisible,
    hideReparseModal,
    confirmReparse,
  } = useChangeDocumentParser();

  const {
    renameLoading,
    onRenameOk,
    renameVisible,
    hideRenameModal,
    showRenameModal,
    initialName,
  } = useRenameDocument();

  const { showLog, logInfo, logVisible, hideLog, datasetId, logId } =
    useShowLog(documents);

  const [tableContainer, setTableContainer] =
    React.useState<HTMLDivElement | null>(null);
  const [infoDocument, setInfoDocument] = React.useState<IDocumentInfo | null>(
    null,
  );
  const showDocumentInfo = React.useCallback((record: IDocumentInfo) => {
    setInfoDocument(record);
  }, []);
  const hideDocumentInfo = React.useCallback(() => {
    setInfoDocument(null);
  }, []);

  const columns = useDatasetTableColumns({
    showChangeParserModal,
    showRenameModal,
    showManageMetadataModal,
    showLog,
    showInfo: showDocumentInfo,
    setRowSelection,
    onEnterFolder,
  });

  // Folders are rows of the same table. They are built as the minimum document
  // shape the cells read; their ids cannot collide with a document id.
  const rows = useMemo(() => {
    const folderRows: IDocumentInfo[] =
      (pagination.current ?? 1) === 1
        ? (folders ?? []).map(
            (folder) =>
              ({
                id: `folder:${folder.path}`,
                name: folder.name,
                type: 'folder',
                is_folder: true,
                source_locator: folder.path,
                size: 0,
                chunk_count: folder.total,
                progress: 0,
                process_duration: 0,
                parser_config: {},
                parser_id: '',
                pipeline_id: '',
                pipeline_version_id: '',
                create_time: 0,
                create_date: '',
                created_by: '',
                dataset_id: '',
                nickname: '',
                operator_permission: 0,
              }) as unknown as IDocumentInfo,
          )
        : [];
    return [...folderRows, ...documents];
  }, [documents, folders, pagination.current]);
  const currentPagination = useMemo(() => {
    return {
      pageIndex: (pagination.current || 1) - 1,
      pageSize: pagination.pageSize || 10,
    };
  }, [pagination]);

  const table = useReactTable({
    data: rows,
    columns,
    onSortingChange: setSorting,
    onColumnFiltersChange: setColumnFilters,
    getCoreRowModel: getCoreRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
    getSortedRowModel: getSortedRowModel(),
    getFilteredRowModel: getFilteredRowModel(),
    enableRowSelection: (row) =>
      !row.original.is_folder &&
      hasEditPermission(row.original.operator_permission ?? 0),
    onColumnVisibilityChange: setColumnVisibility,
    onRowSelectionChange: setRowSelection,
    getRowId: (row) => row.id, // Use document ID instead of row index
    manualPagination: true, //we're doing manual "server-side" pagination
    state: {
      sorting,
      columnFilters,
      columnVisibility,
      rowSelection,
      pagination: currentPagination,
    },
    rowCount: pagination.total ?? 0,
  });

  const metadataItems = [
    {
      key: 'size',
      content: formatBytes(knowledgeBase?.size ?? 0),
    },
    {
      key: 'pending',
      content: t('knowledgeDetails.filesPending', { count: pendingCount }),
    },
    {
      key: 'parsing',
      content: t('knowledgeDetails.filesParsing', { count: parsingCount }),
    },
  ];

  return (
    <>
      <div
        ref={setTableContainer}
        className="relative flex min-h-0 flex-1 flex-col"
      >
        <PaginatedTableLayout
          footerLeading={
            <ResourceMetadata
              createTime={formatDatasetCreateTime(knowledgeBase?.create_time)}
              items={metadataItems}
            />
          }
          pagination={
            <RAGFlowPagination
              {...pick(pagination, 'current', 'pageSize')}
              total={pagination.total}
              onChange={(page, pageSize) => {
                setPagination({ page, pageSize });
              }}
            ></RAGFlowPagination>
          }
          floatingBar={bulkOperateBar}
        >
          <TableHeader>
            {table.getHeaderGroups().map((headerGroup) => (
              <TableRow key={headerGroup.id}>
                {headerGroup.headers.map((header) => {
                  return (
                    <TableHead key={header.id}>
                      {header.isPlaceholder
                        ? null
                        : flexRender(
                            header.column.columnDef.header,
                            header.getContext(),
                          )}
                    </TableHead>
                  );
                })}
              </TableRow>
            ))}
          </TableHeader>
          <TableBody className="relative">
            {table.getRowModel().rows?.length ? (
              table.getRowModel().rows.map((row) => (
                <TableRow
                  key={row.id}
                  data-testid="document-row"
                  data-doc-name={row.original.name}
                  data-state={row.getIsSelected() && 'selected'}
                  className="group"
                >
                  {row.getVisibleCells().map((cell) => (
                    <TableCell
                      key={cell.id}
                      className={cell.column.columnDef.meta?.cellClassName}
                    >
                      {flexRender(
                        cell.column.columnDef.cell,
                        cell.getContext(),
                      )}
                    </TableCell>
                  ))}
                </TableRow>
              ))
            ) : (
              <TableRow>
                <TableCell
                  colSpan={columns.length}
                  className="h-24 text-center"
                >
                  <Empty type={EmptyType.Data} />
                </TableCell>
              </TableRow>
            )}
          </TableBody>
        </PaginatedTableLayout>
        {infoDocument && tableContainer && (
          <DocumentInfoSheet
            document={infoDocument}
            container={tableContainer}
            onClose={hideDocumentInfo}
          />
        )}
      </div>
      {changeParserVisible && (
        <ChangeParserDialog
          record={changeParserRecord}
          onOk={onChangeParserOk}
          hideModal={hideChangeParserModal}
          loading={changeParserLoading}
          readOnly={
            !hasManagePermissionPermission(
              changeParserRecord.operator_permission ?? 0,
            )
          }
        />
      )}

      {reparseVisible && (
        <ReparseConfirmDialog
          visible={reparseVisible}
          onOk={confirmReparse}
          onCancel={hideReparseModal}
        />
      )}

      {renameVisible && (
        <RenameDialog
          visible={renameVisible}
          onOk={onRenameOk}
          loading={renameLoading}
          hideModal={hideRenameModal}
          initialName={initialName}
        ></RenameDialog>
      )}

      {logVisible && (
        <ProcessLogModal
          title={t('knowledgeDetails.fileLogs')}
          visible={logVisible}
          onCancel={() => hideLog()}
          logInfo={logInfo}
          datasetId={datasetId}
          logId={logId}
        />
      )}
    </>
  );
}
