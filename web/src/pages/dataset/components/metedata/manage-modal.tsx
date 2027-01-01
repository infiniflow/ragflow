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

import { DataTable } from '@/components/data-table';
import { BulkOperateBar } from '@/components/bulk-operate-bar';
import {
  ConfirmDeleteDialog,
  ConfirmDeleteDialogNode,
} from '@/components/confirm-delete-dialog';
import { EmptyType } from '@/components/empty/constant';
import Empty from '@/components/empty/empty';
import { Button } from '@/components/ui/button';
import { Modal } from '@/components/ui/modal/modal';
import { Switch } from '@/components/ui/switch';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { MetadataManagedFieldsHint } from '@/ee/components/metadata-managed-fields-hint';
import { useSetModalState } from '@/hooks/common-hooks';
import { useRowSelection } from '@/hooks/logic-hooks/use-row-selection';
import {
  getCoreRowModel,
  getFilteredRowModel,
  getPaginationRowModel,
  getSortedRowModel,
  useReactTable,
} from '@tanstack/react-table';
import { Plus, Trash2 } from 'lucide-react';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  getMetadataValueTypeLabel,
  MetadataType,
  metadataValueTypeEnum,
} from './constant';
import {
  useManageMetaDataModal,
  useOperateData,
  util,
} from './hooks/use-manage-modal';
import {
  IBuiltInMetadataItem,
  IManageModalProps,
  IMetaDataTableData,
} from './interface';
import { useMetadataColumns } from './manage-modal-column';
import { ManageValuesModal } from './manage-values-modal';

type MetadataSettingsTab = 'generation' | 'built-in';

export const ManageMetadataModal = (props: IManageModalProps) => {
  const {
    title,
    visible,
    hideModal,
    isDeleteSingleValue,
    tableData: originalTableData,
    isCanAdd,
    readOnly = false,
    type: metadataType,
    otherData,
    isEditField,
    isAddValue,
    isShowDescription = false,
    isShowValueSwitch = false,
    isVerticalShowValue = true,
    builtInMetadata,
    isLocalSave,
    success,
    documentIds,
    secondTitle,
    testId,
    okButtonTestId,
    addButtonTestId,
    nestedModalTestId,
    nestedModalOkButtonTestId,
  } = props;
  const { t } = useTranslation();
  const [valueData, setValueData] = useState<IMetaDataTableData>({
    field: '',
    description: '',
    values: [],
    valueType: metadataValueTypeEnum.string,
  });

  const [activeTab, setActiveTab] = useState<MetadataSettingsTab>('generation');
  const [currentValueIndex, setCurrentValueIndex] = useState<number>(0);
  const [builtInSelection, setBuiltInSelection] = useState<
    IBuiltInMetadataItem[]
  >([]);

  const {
    tableData,
    setTableData,
    handleDeleteSingleValue,
    handleDeleteSingleRow,
    handleSave,
    addUpdateValue,
    addDeleteValue,
    handleDeleteBatchRow,
    saveError,
    clearSaveError,
  } = useManageMetaDataModal(
    originalTableData,
    metadataType,
    otherData,
    documentIds,
    isLocalSave,
  );
  // const { handleMenuClick } = useHandleMenuClick();
  const [shouldSave, setShouldSave] = useState(false);
  const [isAddValueMode, setIsAddValueMode] = useState(false);
  const {
    visible: manageValuesVisible,
    showModal: showManageValuesModal,
    hideModal: hideManageValuesModal,
  } = useSetModalState();

  const hideManageValuesModalFunc = () => {
    setIsAddValueMode(false);
    hideManageValuesModal();
  };

  const builtInRows = useMemo(
    () => [
      {
        field: 'update_time',
        valueType: 'time',
        description: t('knowledgeConfiguration.builtIn'),
      },
      {
        field: 'file_name',
        valueType: 'string',
        description: t('knowledgeConfiguration.builtIn'),
      },
    ],
    [t],
  );
  const builtInTypeByKey = useMemo(
    () =>
      new Map(
        builtInRows.map((row) => [
          row.field,
          row.valueType as IBuiltInMetadataItem['type'],
        ]),
      ),
    [builtInRows],
  );

  useEffect(() => {
    if (!visible) return;
    clearSaveError();
    setBuiltInSelection(
      (builtInMetadata || []).map((item) => {
        if (typeof item === 'string') {
          return {
            key: item,
            type: builtInTypeByKey.get(item) || 'string',
          };
        }
        return {
          ...item,
          key: item.key,
          type: (item.type ||
            builtInTypeByKey.get(item.key) ||
            'string') as IBuiltInMetadataItem['type'],
        };
      }),
    );
    setActiveTab('generation');
  }, [builtInMetadata, builtInTypeByKey, visible, clearSaveError]);

  const builtInSelectionKeys = useMemo(
    () => new Set(builtInSelection.map((item) => item.key)),
    [builtInSelection],
  );

  const handAddValueRow = () => {
    if (readOnly) return;
    setValueData({
      field: '',
      description: '',
      values:
        metadataType === MetadataType.Setting ||
        metadataType === MetadataType.SingleFileSetting
          ? []
          : [''],
      valueType: metadataValueTypeEnum.string,
    });
    setCurrentValueIndex(tableData.length || 0);
    setIsAddValueMode(true);
    showManageValuesModal();
  };
  const handleEditValueRow = useCallback(
    (data: IMetaDataTableData, index: number) => {
      if (readOnly) return;
      setCurrentValueIndex(index);
      setValueData(data);
      showManageValuesModal();
    },
    [readOnly, showManageValuesModal],
  );
  const { rowSelection, rowSelectionIsEmpty, setRowSelection, selectedCount } =
    useRowSelection();
  const { columns, deleteDialogContent } = useMetadataColumns({
    isDeleteSingleValue: !!isDeleteSingleValue,
    readOnly,
    metadataType,
    setTableData,
    handleDeleteSingleValue,
    handleDeleteSingleRow,
    handleEditValueRow,
    isShowDescription,
    setShouldSave,
    addUpdateValue,
  });

  const table = useReactTable({
    data: tableData as IMetaDataTableData[],
    columns,
    getCoreRowModel: getCoreRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
    getSortedRowModel: getSortedRowModel(),
    getFilteredRowModel: getFilteredRowModel(),
    onRowSelectionChange: setRowSelection,
    manualPagination: true,
    state: {
      rowSelection,
    },
  });

  const handleSaveValues = (data: IMetaDataTableData) => {
    if (readOnly) return;
    setTableData((prev) =>
      util.upsertMetadataTableData(prev, currentValueIndex, data),
    );
    // The values dialog only updates the table the reader is looking at. The
    // modal's own Save is the one write: confirming here and then saving again
    // sent the same edit twice, and the server - which reads the metadata before
    // it writes - recorded one version per request.
    setIsAddValueMode(false);
  };

  useEffect(() => {
    if (shouldSave && !readOnly) {
      const timer = setTimeout(() => {
        handleSave({ callback: () => {}, builtInMetadata: builtInSelection });
        setShouldSave(false);
      }, 0);
      return () => clearTimeout(timer);
    }
  }, [tableData, shouldSave, handleSave, builtInSelection, readOnly]);

  const existsKeys = useMemo(() => {
    return tableData.map((item) => item.field);
  }, [tableData]);

  const { handleDelete } = useOperateData({
    rowSelection,
    list: tableData,
    handleDeleteBatchRow,
  });

  const operateList = [
    {
      id: 'delete',
      label: t('common.delete'),
      icon: <Trash2 />,
      onClick: async () => {
        if (readOnly) return;
        await handleDelete();
        setRowSelection({});
        // if (code === 0) {
        //   setRowSelection({});
        // }
      },
    },
  ];
  const showBulkOperateBar = !readOnly && !rowSelectionIsEmpty;
  const handleModalOk = async () => {
    if (readOnly) {
      hideModal();
      return;
    }
    const res = await handleSave({
      callback: hideModal,
      builtInMetadata: builtInSelection,
    });
    success?.(res);
  };
  // The bulk bar shares the footer row with Cancel/Save so it never covers
  // the metadata table above.
  const footer = (
    <div className="flex w-full items-center justify-between gap-4">
      <div className="flex min-w-0 items-center flex-1 justify-center">
        {showBulkOperateBar && (
          <BulkOperateBar
            list={operateList}
            count={selectedCount}
            unit={t('knowledgeDetails.metadata.fields')}
            className="static mx-0"
          />
        )}
      </div>
      <div className="flex shrink-0 justify-end gap-2">
        <button
          type="button"
          onClick={hideModal}
          className="px-2 py-1 border border-border-button rounded-md hover:bg-bg-card hover:text-text-primary"
        >
          {t('modal.cancelText')}
        </button>
        <button
          type="button"
          onClick={handleModalOk}
          data-testid={okButtonTestId}
          className="px-2 py-1 bg-primary text-primary-foreground rounded-md hover:bg-primary/90"
        >
          {t('common.save')}
        </button>
      </div>
    </div>
  );
  return (
    <>
      <Modal
        title={title}
        open={visible}
        onCancel={hideModal}
        maskClosable={false}
        showfooter={!readOnly}
        okText={t('common.save')}
        testId={testId}
        okButtonTestId={okButtonTestId}
        footer={footer}
        onOk={handleModalOk}
      >
        <>
          <div className="relative flex flex-col gap-2">
            <div className="flex items-center justify-between">
              <div className="w-1/2 text-truncate">
                {secondTitle || t('knowledgeDetails.metadata.metadata')}
              </div>
              <div>
                {isCanAdd &&
                  !readOnly &&
                  activeTab !== 'built-in' &&
                  !(
                    metadataType === MetadataType.Setting ||
                    metadataType === MetadataType.SingleFileSetting
                  ) && (
                    <Button
                      variant={'ghost'}
                      className="border border-border-button"
                      type="button"
                      onClick={handAddValueRow}
                      data-testid={addButtonTestId}
                    >
                      <Plus />
                      {t('common.add')}
                    </Button>
                  )}
              </div>
            </div>

            <MetadataManagedFieldsHint
              metadataType={metadataType}
              doc={otherData}
            />
            {metadataType === MetadataType.Setting ||
            metadataType === MetadataType.SingleFileSetting ? (
              <Tabs
                value={activeTab}
                onValueChange={(v) => setActiveTab(v as MetadataSettingsTab)}
              >
                <div className="flex gap-4 items-center justify-between">
                  <TabsList className="w-fit">
                    <TabsTrigger value="generation">
                      {t('knowledgeDetails.metadata.generation')}
                    </TabsTrigger>
                    <TabsTrigger value="built-in">
                      {t('knowledgeDetails.metadata.builtIn')}
                    </TabsTrigger>
                  </TabsList>

                  <div>
                    {/* {metadataType === MetadataType.Manage && (
                      <Button
                        variant={'ghost'}
                        className="border border-border-button"
                        type="button"
                        onClick={handleMenuClick(Routes.DataSetSetting, {
                          openMetadata: true,
                        })}
                      >
                        {t('knowledgeDetails.metadata.toMetadataSetting')}
                      </Button>
                    )} */}
                    {isCanAdd && !readOnly && activeTab !== 'built-in' && (
                      <Button
                        variant="outline"
                        type="button"
                        onClick={handAddValueRow}
                        data-testid={addButtonTestId}
                      >
                        <Plus />
                        {t('common.add')}
                      </Button>
                    )}
                  </div>
                </div>

                <TabsContent value="generation">
                  <DataTable
                    table={table}
                    columnsLength={columns.length}
                    rootClassName="max-h-[800px]"
                    bodyClassName="relative"
                    rowClassName="group"
                    emptyContent={<Empty type={EmptyType.Data} />}
                  />
                </TabsContent>
                <TabsContent value="built-in">
                  <Table rootClassName="max-h-[800px]">
                    <TableHeader>
                      <TableRow>
                        <TableHead>
                          {t('knowledgeDetails.metadata.field')}
                        </TableHead>
                        <TableHead>
                          {t('knowledgeDetails.metadata.type')}
                        </TableHead>
                        <TableHead>
                          {t('knowledgeDetails.metadata.description')}
                        </TableHead>
                        <TableHead className="[text-align:end]">
                          {t('knowledgeDetails.metadata.action')}
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody className="relative">
                      {builtInRows.map((row) => (
                        <TableRow key={row.field}>
                          <TableCell>
                            <div className="text-sm text-accent-primary">
                              {row.field}
                            </div>
                          </TableCell>
                          <TableCell>
                            <div className="text-sm">
                              {getMetadataValueTypeLabel(
                                row.valueType as IMetaDataTableData['valueType'],
                              )}
                            </div>
                          </TableCell>
                          <TableCell>
                            <div className="text-sm truncate max-w-32">
                              {row.description}
                            </div>
                          </TableCell>
                          <TableCell className="[text-align:end]">
                            <Switch
                              checked={builtInSelectionKeys.has(row.field)}
                              onCheckedChange={(checked) => {
                                setBuiltInSelection((prev) => {
                                  if (checked) {
                                    const nextType =
                                      row.valueType as IBuiltInMetadataItem['type'];
                                    if (
                                      prev.some(
                                        (item) => item.key === row.field,
                                      )
                                    ) {
                                      return prev.map((item) =>
                                        item.key === row.field
                                          ? { ...item, type: nextType }
                                          : item,
                                      );
                                    }
                                    return [
                                      ...prev,
                                      { key: row.field, type: nextType },
                                    ];
                                  }
                                  return prev.filter(
                                    (item) => item.key !== row.field,
                                  );
                                });
                              }}
                            />
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </TabsContent>
              </Tabs>
            ) : (
              <DataTable
                table={table}
                columnsLength={columns.length}
                rootClassName="max-h-[800px]"
                bodyClassName="relative"
                rowClassName="group"
                emptyContent={<Empty type={EmptyType.Data} />}
              />
            )}

            {/* {showBulkOperateBar && (
              <BulkOperateBar
                list={operateList}
                count={selectedCount}
                unit={t('knowledgeDetails.metadata.fields')}
              ></BulkOperateBar>
            )} */}

            {/* Last line before the footer: a refused save (e.g. a type the
                dataset declared differently) is explained next to Save. */}
            {saveError && (
              <div
                role="alert"
                data-testid="metadata-save-error"
                className="sticky bottom-0 bg-bg-base text-state-error text-sm"
              >
                {saveError}
              </div>
            )}
          </div>
          {metadataType === MetadataType.Manage && (
            <div className=" absolute bottom-6 start-5 text-text-secondary text-sm">
              {t('knowledgeDetails.metadata.toMetadataSettingTip')}
            </div>
          )}
        </>
      </Modal>
      {manageValuesVisible && (
        <ManageValuesModal
          title={
            <div>
              {metadataType === MetadataType.Setting ||
              metadataType === MetadataType.SingleFileSetting
                ? t('knowledgeDetails.metadata.fieldSetting')
                : isAddValueMode
                  ? t('knowledgeDetails.metadata.addMetadata')
                  : t('knowledgeDetails.metadata.editMetadata')}
            </div>
          }
          type={metadataType}
          existsKeys={existsKeys}
          visible={manageValuesVisible}
          hideModal={hideManageValuesModalFunc}
          data={valueData}
          onSave={handleSaveValues}
          addUpdateValue={addUpdateValue}
          addDeleteValue={addDeleteValue}
          isEditField={isEditField || isAddValueMode}
          isAddValue={isAddValue || isAddValueMode}
          isAddValueMode={isAddValueMode}
          isShowDescription={isShowDescription}
          isShowValueSwitch={isShowValueSwitch}
          isShowType={true}
          isVerticalShowValue={isVerticalShowValue}
          testId={nestedModalTestId}
          okButtonTestId={nestedModalOkButtonTestId}
          addValueButtonTestId="ds-settings-metadata-add-modal-add-value-btn"
          //   handleDeleteSingleValue={handleDeleteSingleValue}
          //   handleDeleteSingleRow={handleDeleteSingleRow}
        />
      )}

      {deleteDialogContent.visible && (
        <ConfirmDeleteDialog
          open={deleteDialogContent.visible}
          onCancel={deleteDialogContent.onCancel}
          onOk={deleteDialogContent.onOk}
          title={deleteDialogContent.title}
          content={{
            node: (
              <ConfirmDeleteDialogNode
                name={deleteDialogContent.name}
                warnText={deleteDialogContent.warnText}
              />
            ),
          }}
        />
      )}
    </>
  );
};
