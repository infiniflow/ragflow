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

import {
  BulkOperateBar,
  BulkOperateItemType,
} from '@/components/bulk-operate-bar';
import { FileUploadDialog } from '@/components/file-upload-dialog';
import ListFilterBar from '@/components/list-filter-bar';
import { PrivilegeManagementDialog } from '@/ee/components/privilege-management/privilege-management-dialog';
import { RenameDialog } from '@/components/rename-dialog';
import { Button } from '@/components/ui/button';
import { CardContent, CardHeader } from '@/components/ui/card';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { useDatasetEditButtonDisabled } from '@/ee/hooks/logic-hooks/use-permission';
import { useGoToPreviousPageOnEmpty } from '@/hooks/logic-hooks';
import { useClearSelectionOnPageChange } from '@/hooks/logic-hooks/use-clear-selection-on-page-change';
import {
  useRowSelection,
  useSelectedIds,
} from '@/hooks/logic-hooks/use-row-selection';
import {
  useFetchDocumentDirectories,
  useFetchDocumentList,
} from '@/hooks/use-document-request';
import { LucidePlus } from 'lucide-react';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { PageFrame } from '@/components/page-frame';
import { MetadataType } from '../components/metedata/constant';
import { useManageMetadata } from '../components/metedata/hooks/use-manage-modal';
import { ManageMetadataModal } from '../components/metedata/manage-modal';
import { useKnowledgeBaseContext } from '../contexts/knowledge-base-context';
import { CancelParsingDropdown } from './cancel-parsing-dropdown';
import { DatasetDirectoryBar } from './dataset-directory-bar';
import { DatasetTable } from './dataset-table';
import { LocalSourcePanel } from './local-source-panel';
import { useBulkOperateDataset } from './use-bulk-operate-dataset';
import { useCreateEmptyDocument } from './use-create-empty-document';
import { useSelectDatasetFilters } from './use-select-filters';
import {
  ShowPrivilegeModalContext,
  useShowPrivilegeDialog,
} from '@/ee/pages/dataset/dataset/use-show-privilege-dialog';
import { useHandleUploadDocument } from './use-upload-document';

/** Wait for catalog success before pruning restored choices, so loading cannot discard them. */
export default function Dataset() {
  const datasetEditButtonDisabled = useDatasetEditButtonDisabled();

  const { t } = useTranslation();
  const { knowledgeBase } = useKnowledgeBaseContext();
  const {
    documentUploadVisible,
    hideDocumentUploadModal,
    showDocumentUploadModal,
    onDocumentUploadOk,
    documentUploadLoading,
  } = useHandleUploadDocument(knowledgeBase?.pipeline_id);
  // Folder the user has navigated into, relative to the source root. Uploaded
  // documents live at the root, so the default view is unchanged.
  const [parentPath, setParentPath] = useState('');

  const {
    searchString,
    documents,
    pagination,
    handleInputChange,
    setPagination,
    filterValue,
    handleFilterSubmit,
    loading,
    checkValue,
  } = useFetchDocumentList(true, parentPath);
  const { folders } = useFetchDocumentDirectories(
    knowledgeBase?.id,
    parentPath,
  );
  // Switching datasets must start at that dataset's root: a folder from the
  // previous one does not exist here and would render an empty list.
  const datasetId = knowledgeBase?.id;
  useEffect(() => {
    setParentPath('');
  }, [datasetId]);

  useGoToPreviousPageOnEmpty(documents?.length, loading);

  const { filters, filterLoaded, onOpenChange, filterGroup } =
    useSelectDatasetFilters();

  const {
    createLoading,
    onCreateOk,
    createVisible,
    hideCreateModal,
    showCreateModal,
  } = useCreateEmptyDocument();

  const {
    manageMetadataVisible,
    showManageMetadataModal,
    hideManageMetadataModal,
    tableData,
    config: metadataConfig,
  } = useManageMetadata();

  useEffect(() => {
    checkValue(filters, filterLoaded);
  }, [checkValue, filterLoaded, filters]);

  const {
    rowSelection,
    rowSelectionIsEmpty,
    setRowSelection,
    selectedCount,
    clearRowSelection,
  } = useRowSelection();

  useClearSelectionOnPageChange(pagination, clearRowSelection);

  const {
    handShowPrivilegeModal,
    hidePrivilegeModal,
    privilegeModal,
    recordWithSourceType,
  } = useShowPrivilegeDialog();

  const { list } = useBulkOperateDataset({
    documents,
    rowSelection,
    setRowSelection,
    handShowPrivilegeModal,
  });

  const { selectedIds: selectedRowKeys } = useSelectedIds(
    rowSelection,
    documents,
  );

  const handleAddMetadataWithDocuments = () => {
    showManageMetadataModal({
      type: MetadataType.Manage,
      isCanAdd: true,
      isEditField: false,
      isDeleteSingleValue: true,
      isAddValue: true,
      secondTitle: (
        <>
          {t('knowledgeDetails.metadata.selectFiles', {
            count: selectedCount,
          })}
        </>
      ),
      title: (
        <div className="flex flex-col gap-2">
          <div className="text-base font-normal">
            {t('knowledgeDetails.metadata.manageMetadata')}
          </div>
        </div>
      ),
      documentIds: selectedRowKeys,
    });
  };

  const updatedList = list.map((item) => {
    if (item.id === 'batch-metadata') {
      return {
        ...item,
        onClick: handleAddMetadataWithDocuments,
      };
    }
    return item;
  });

  return (
    <PageFrame>
      <CardHeader as="header" className="p-5 space-y-0 shrink-0">
        <ListFilterBar
          onSearchChange={handleInputChange}
          searchString={searchString}
          value={filterValue}
          filterGroup={filterGroup}
          onChange={handleFilterSubmit}
          onOpenChange={onOpenChange}
          filters={filters}
          className="items-end"
          leftPanel={
            <div className="min-w-0">
              <h1 className="leading-normal font-medium truncate">
                {t('knowledgeDetails.subbarFiles')}
              </h1>
            </div>
          }
        >
          <div className="flex items-center gap-4">
            <CancelParsingDropdown />
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button
                  size="icon"
                  disabled={datasetEditButtonDisabled}
                  aria-label={t('knowledgeDetails.addFile')}
                >
                  <LucidePlus />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent className="w-auto min-w-40" align="end">
                <DropdownMenuItem onClick={showDocumentUploadModal}>
                  {t('fileManager.uploadFile')}
                </DropdownMenuItem>
                <DropdownMenuItem onClick={showCreateModal}>
                  {t('knowledgeDetails.emptyFiles')}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </ListFilterBar>
      </CardHeader>

      <CardContent className="px-5 py-0 flex-1 min-h-0 flex flex-col">
        <ShowPrivilegeModalContext.Provider value={{ handShowPrivilegeModal }}>
          <div className="pt-3">
            <LocalSourcePanel />
          </div>
          <DatasetDirectoryBar
            parentPath={parentPath}
            onChange={(path) => {
              clearRowSelection();
              setParentPath(path);
              setPagination({ page: 1 });
            }}
          />
          <DatasetTable
            folders={folders}
            onEnterFolder={(path) => {
              clearRowSelection();
              setParentPath(path);
              setPagination({ page: 1 });
            }}
            documents={documents}
            pagination={pagination}
            setPagination={setPagination}
            rowSelection={rowSelection}
            setRowSelection={setRowSelection}
            showManageMetadataModal={showManageMetadataModal}
            loading={loading}
            bulkOperateBar={
              rowSelectionIsEmpty ? undefined : (
                <BulkOperateBar
                  className="bottom-[calc(100%+0.75rem)]"
                  list={updatedList as BulkOperateItemType[]}
                  count={selectedCount}
                />
              )
            }
          ></DatasetTable>
        </ShowPrivilegeModalContext.Provider>

        {documentUploadVisible && (
          <FileUploadDialog
            hideModal={hideDocumentUploadModal}
            onOk={onDocumentUploadOk}
            loading={documentUploadLoading}
            showParseOnCreation
            isTableParser={knowledgeBase?.chunk_method === 'table'}
          ></FileUploadDialog>
        )}
        {createVisible && (
          <RenameDialog
            hideModal={hideCreateModal}
            onOk={onCreateOk}
            loading={createLoading}
            title={t('knowledgeDetails.fileName')}
          ></RenameDialog>
        )}
        {manageMetadataVisible && (
          <ManageMetadataModal
            title={
              metadataConfig.title || (
                <div className="flex flex-col gap-2">
                  <div className="text-base font-normal">
                    {t('knowledgeDetails.metadata.manageMetadata')}
                  </div>
                  {/* <div className="text-sm text-text-secondary">
                    {t('knowledgeDetails.metadata.manageMetadataForDataset')}
                  </div> */}
                </div>
              )
            }
            visible={manageMetadataVisible}
            hideModal={() => {
              setRowSelection({});
              hideManageMetadataModal();
            }}
            // selectedRowKeys={selectedRowKeys}
            tableData={tableData}
            isCanAdd={metadataConfig.isCanAdd}
            readOnly={metadataConfig.readOnly}
            isAddValue={metadataConfig.isAddValue}
            isVerticalShowValue={metadataConfig.isVerticalShowValue}
            isEditField={metadataConfig.isEditField}
            isDeleteSingleValue={metadataConfig.isDeleteSingleValue}
            secondTitle={metadataConfig.secondTitle}
            type={metadataConfig.type}
            documentIds={metadataConfig.documentIds}
            otherData={metadataConfig.record}
          />
        )}
      </CardContent>
      {/* </section> */}
      {privilegeModal && (
        <PrivilegeManagementDialog
          hideModal={hidePrivilegeModal}
          initialValues={recordWithSourceType}
        ></PrivilegeManagementDialog>
      )}
      {/* </> */}
    </PageFrame>
  );
}
