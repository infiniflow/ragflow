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

import { Button } from '@/components/ui/button';
import {
  SelectAllCheckbox,
  SelectRowCheckbox,
} from '@/components/ui/selection-checkbox';
import { DatePicker } from '@/components/ui/date-picker';
import { Input } from '@/components/ui/input';
import message from '@/components/ui/message';
import { formatDate } from '@/utils/date';
import { ColumnDef, Row, Table } from '@tanstack/react-table';
import dayjs from 'dayjs';
import { ListChevronsDownUp, LucidePencil, Trash2 } from 'lucide-react';
import React, { useCallback, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  getMetadataValueTypeLabel,
  isBlankMetadataValue,
  MetadataDeleteMap,
  MetadataType,
  metadataValueTypeEnum,
} from './constant';
import { IMetaDataTableData, MetadataValueType } from './interface';

interface IUseMetadataColumns {
  isDeleteSingleValue: boolean;
  metadataType: MetadataType;
  handleDeleteSingleValue: (field: string, value: string) => void;
  handleDeleteSingleRow: (field: string) => void;
  handleEditValueRow: (data: IMetaDataTableData, index: number) => void;
  isShowDescription: boolean;
  readOnly: boolean;
  setTableData: React.Dispatch<React.SetStateAction<IMetaDataTableData[]>>;
  setShouldSave: React.Dispatch<React.SetStateAction<boolean>>;
  addUpdateValue: (
    key: string,
    originalValue: string,
    newValue: string | string[],
    type?: MetadataValueType,
  ) => void;
}

export const useMetadataColumns = ({
  isDeleteSingleValue,
  metadataType,
  handleDeleteSingleValue,
  handleDeleteSingleRow,
  handleEditValueRow,
  isShowDescription,
  readOnly,
  setTableData,
  setShouldSave,
  addUpdateValue,
}: IUseMetadataColumns) => {
  const { t } = useTranslation();
  const [deleteDialogContent, setDeleteDialogContent] = useState({
    visible: false,
    title: '',
    name: '',
    warnText: '',
    onOk: () => {},
    onCancel: () => {},
  });
  // const [expanded, setExpanded] = useState(true);
  const [editingValue, setEditingValue] = useState<{
    field: string;
    value: string;
    newValue: string;
    valueType: MetadataValueType;
  } | null>(null);
  const [rowExpandedStates, setRowExpandedStates] = useState<
    Record<string, boolean>
  >({});

  const handleEditValue = (
    field: string,
    value: string,
    valueType: MetadataValueType,
  ) => {
    setEditingValue({ field, value, newValue: value, valueType });
  };

  const saveEditedValue = useCallback(
    (newValue?: {
      field: string;
      value: string;
      newValue: string;
      valueType: MetadataValueType;
    }) => {
      const realValue = newValue || editingValue;
      if (realValue) {
        // Clearing a value is the delete action, not an empty write: the API
        // reads "" as "drop this key", so an emptied cell would delete the whole
        // field (or one entry) instead of editing it.
        if (isBlankMetadataValue(realValue.newValue)) {
          message.warning(t('knowledgeDetails.metadata.valueRequired'));
          setEditingValue(null);
          return;
        }
        setTableData((prev) => {
          return prev.map((row) => {
            if (row.field === realValue.field) {
              const updatedValues = row.values.map((v) =>
                v === realValue.value ? realValue.newValue : v,
              );
              return { ...row, values: updatedValues };
            }
            return row;
          });
        });
        if (realValue.value !== realValue.newValue) {
          addUpdateValue(
            realValue.field,
            realValue.value,
            realValue.newValue,
            realValue.valueType,
          );
        }
        setEditingValue(null);
        setShouldSave(true);
      }
    },
    [editingValue, setTableData, setShouldSave, addUpdateValue, t],
  );

  const cancelEditValue = () => {
    setEditingValue(null);
  };
  const hideDeleteModal = () => {
    setDeleteDialogContent({
      visible: false,
      title: '',
      name: '',
      warnText: '',
      onOk: () => {},
      onCancel: () => {},
    });
  };
  const columns = useMemo(() => {
    const cols: ColumnDef<IMetaDataTableData>[] = [
      ...(!readOnly &&
      (MetadataType.Manage === metadataType ||
        MetadataType.UpdateSingle === metadataType)
        ? [
            {
              id: 'select',
              header: ({ table }: { table: Table<IMetaDataTableData> }) => {
                const isAllSelected = table.getIsAllPageRowsSelected();
                const isSomeSelected = table.getIsSomePageRowsSelected();
                return (
                  <SelectAllCheckbox
                    visible={isAllSelected || isSomeSelected}
                    checked={
                      isAllSelected || (isSomeSelected && 'indeterminate')
                    }
                    onCheckedChange={() =>
                      table.toggleAllPageRowsSelected(
                        !isAllSelected && !isSomeSelected,
                      )
                    }
                    aria-label="Select all"
                  />
                );
              },
              cell: ({
                row,
                table,
              }: {
                row: Row<IMetaDataTableData>;
                table: Table<IMetaDataTableData>;
              }) => {
                const isSelectionActive =
                  table.getIsAllPageRowsSelected() ||
                  table.getIsSomePageRowsSelected();
                return (
                  <SelectRowCheckbox
                    selectionActive={isSelectionActive}
                    checked={row.getIsSelected()}
                    onCheckedChange={(value) => row.toggleSelected(!!value)}
                    aria-label="Select row"
                  />
                );
              },
              enableSorting: false,
              enableHiding: false,
            },
          ]
        : []),
      {
        accessorKey: 'field',
        header: () => <span>{t('knowledgeDetails.metadata.field')}</span>,
        cell: ({ row }) => (
          <div className="text-sm text-accent-primary">
            {row.getValue('field')}
          </div>
        ),
      },

      {
        accessorKey: 'description',
        header: () => <span>{t('knowledgeDetails.metadata.description')}</span>,
        cell: ({ row }) => (
          <div className="text-sm truncate max-w-32">
            {row.getValue('description') || '-'}
          </div>
        ),
      },
      {
        accessorKey: 'valueType',
        header: () => <span>{t('knowledgeDetails.metadata.type')}</span>,
        cell: ({ row }) => (
          <div className="text-sm">
            {getMetadataValueTypeLabel(
              row.original.valueType as IMetaDataTableData['valueType'],
            )}
          </div>
        ),
      },
      {
        accessorKey: 'values',
        header: () => (
          <div className="flex items-center">
            <span>{t('knowledgeDetails.metadata.values')}</span>
            {/* <div
              className="ml-2 p-1 cursor-pointer"
              onClick={() => {
                setExpanded(!expanded);
              }}
            >
              {expanded ? (
                <ListChevronsDownUp size={14} />
              ) : (
                <ListChevronsUpDown size={14} />
              )}
              {expanded}
            </div> */}
          </div>
        ),
        cell: ({ row }) => {
          const values = row.getValue('values') as Array<string>;
          const isRowExpanded = rowExpandedStates[row.original.field] ?? false;

          const toggleRowExpanded = () => {
            setRowExpandedStates((prev) => ({
              ...prev,
              [row.original.field]: !isRowExpanded,
            }));
          };

          const handleToggleExpand = (e: React.MouseEvent) => {
            e.stopPropagation();
            toggleRowExpanded();
          };

          const handleDeleteValueClick =
            (value: string): React.MouseEventHandler =>
            (e) => {
              e.stopPropagation();
              setDeleteDialogContent({
                visible: true,
                title:
                  t('common.delete') +
                  ' ' +
                  t('knowledgeDetails.metadata.value'),
                name: value,
                warnText:
                  MetadataDeleteMap(t)[metadataType as MetadataType]
                    .warnValueText,
                onOk: () => {
                  hideDeleteModal();
                  handleDeleteSingleValue(row.getValue('field'), value);
                },
                onCancel: () => {
                  hideDeleteModal();
                },
              });
            };

          const displayedValues = isRowExpanded ? values : values.slice(0, 2);
          const hasMore = Array.isArray(values) && values.length > 2;

          return (
            <div className="flex gap-1">
              <div className="flex flex-wrap gap-1">
                {displayedValues?.map((value: string) => {
                  const isEditing =
                    editingValue &&
                    editingValue.field === row.getValue('field') &&
                    editingValue.value === value;

                  return isEditing ? (
                    <div key={value}>
                      {row.original.valueType ===
                        metadataValueTypeEnum.time && (
                        <DatePicker
                          value={new Date(editingValue.newValue)}
                          onChange={(value) => {
                            const newValue = {
                              ...editingValue,
                              newValue: dayjs(value).format(
                                'YYYY-MM-DDTHH:mm:ss',
                              ),
                            };
                            setEditingValue(newValue);
                            saveEditedValue(newValue);
                          }}
                          showTimeSelect={true}
                        />
                      )}
                      {row.original.valueType !==
                        metadataValueTypeEnum.time && (
                        <Input
                          type="text"
                          value={editingValue.newValue}
                          onChange={(e) =>
                            setEditingValue({
                              ...editingValue,
                              newValue: e.target.value,
                            })
                          }
                          onBlur={() => saveEditedValue()}
                          onKeyDown={(e) => {
                            if (e.key === 'Enter') {
                              saveEditedValue();
                            } else if (e.key === 'Escape') {
                              cancelEditValue();
                            }
                          }}
                          autoFocus
                          // className="text-sm min-w-20 max-w-32 outline-none bg-transparent px-1 py-0.5"
                        />
                      )}
                    </div>
                  ) : (
                    <Button
                      key={value}
                      variant={'ghost'}
                      className="border border-border-button"
                      disabled={readOnly}
                      onClick={
                        readOnly
                          ? undefined
                          : () =>
                              handleEditValue(
                                row.getValue('field'),
                                value,
                                row.original.valueType ||
                                  metadataValueTypeEnum.string,
                              )
                      }
                      aria-label={readOnly ? undefined : 'Edit'}
                    >
                      <div className="flex gap-1 items-center">
                        <div className="text-sm truncate max-w-24">
                          {row.original.valueType === metadataValueTypeEnum.time
                            ? formatDate(value)
                            : value}
                        </div>
                        {isDeleteSingleValue && !readOnly && (
                          <Button
                            variant={'delete'}
                            className="p-0 bg-transparent"
                            onClick={handleDeleteValueClick(value)}
                          >
                            <Trash2 />
                          </Button>
                        )}
                      </div>
                    </Button>
                  );
                })}
              </div>
              {hasMore && !isRowExpanded && (
                <Button
                  variant={'ghost'}
                  className="border border-border-button h-auto px-2 py-1"
                  onClick={handleToggleExpand}
                >
                  <div className="text-text-secondary">
                    +{values.length - 2}
                  </div>
                </Button>
              )}
              {hasMore && isRowExpanded && (
                // <div className="self-end mt-1">
                <Button
                  variant={'ghost'}
                  className="bg-transparent px-2 py-1"
                  onClick={handleToggleExpand}
                >
                  <div className="text-text-secondary">
                    <ListChevronsDownUp size={14} />
                  </div>
                </Button>
                // </div>
              )}
            </div>
          );
        },
      },
      {
        accessorKey: 'action',
        header: () => <span>{t('knowledgeDetails.metadata.action')}</span>,
        meta: {
          cellClassName: 'w-12',
        },
        cell: ({ row }) =>
          readOnly ? null : (
            <div className=" flex opacity-0 group-hover:opacity-100 gap-2">
              <Button
                variant="ghost"
                size="icon-sm"
                onClick={() => {
                  handleEditValueRow(row.original, row.index);
                }}
              >
                <LucidePencil />
              </Button>
              <Button
                variant="delete"
                size="icon-sm"
                onClick={() => {
                  setDeleteDialogContent({
                    visible: true,
                    title:
                      // t('common.delete') +
                      // ' ' +
                      // t('knowledgeDetails.metadata.metadata')
                      MetadataDeleteMap(t)[metadataType as MetadataType].title,
                    name: row.getValue('field'),
                    warnText:
                      MetadataDeleteMap(t)[metadataType as MetadataType]
                        .warnFieldText,
                    onOk: () => {
                      hideDeleteModal();
                      handleDeleteSingleRow(row.getValue('field'));
                    },
                    onCancel: () => {
                      hideDeleteModal();
                    },
                  });
                }}
              >
                <Trash2 />
              </Button>
            </div>
          ),
      },
    ];

    if (!isShowDescription) {
      return cols.filter((col) => {
        if (readOnly && 'accessorKey' in col && col.accessorKey === 'action') {
          return false;
        }
        if ('accessorKey' in col && col.accessorKey === 'description') {
          return false;
        }
        return true;
      });
    }
    if (readOnly) {
      return cols.filter(
        (col) => !('accessorKey' in col && col.accessorKey === 'action'),
      );
    }
    return cols;
  }, [
    handleDeleteSingleRow,
    t,
    handleDeleteSingleValue,
    isShowDescription,
    readOnly,
    isDeleteSingleValue,
    handleEditValueRow,
    metadataType,
    // expanded,
    editingValue,
    saveEditedValue,
    rowExpandedStates,
  ]);

  return {
    columns,
    deleteDialogContent,
  };
};
