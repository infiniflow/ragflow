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
import { useSaveBuiltinMetadata } from '@/ee/pages/dataset/components/metedata/hooks/use-save-builtin-metadata';
import { useSetModalState } from '@/hooks/common-hooks';
import { useSelectedIds } from '@/hooks/logic-hooks/use-row-selection';
import { DocumentApiAction } from '@/hooks/use-document-request';
import {
  getMetaDataService,
  kbUpdateMetaData,
  updateDocumentMetaDataConfig,
  updateDocumentsMetadata,
} from '@/services/knowledge-service';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { RowSelectionState } from '@tanstack/react-table';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useParams } from 'react-router';
import {
  DEFAULT_VALUE_TYPE,
  isBlankMetadataValue,
  MetadataType,
  metadataValueTypeEnum,
} from '../constant';
import {
  IBuiltInMetadataItem,
  IMetaDataReturnJSONSettings,
  IMetaDataReturnJSONType,
  IMetaDataReturnType,
  IMetaDataTableData,
  MetadataOperations,
  MetadataValueType,
  ShowManageMetadataModalProps,
  UpdateOperation,
} from '../interface';

export const util = {
  changeToMetaDataTableData(data: IMetaDataReturnType): IMetaDataTableData[] {
    const res = Object.entries(data).map(
      ([key, value]: [
        string,
        (
          | { type: string; values: Array<Array<string | number>> }
          | Array<Array<string | number>>
        ),
      ]) => {
        if (Array.isArray(value)) {
          const values = value.map(([v]) => v.toString());
          return {
            field: key,
            valueType: DEFAULT_VALUE_TYPE,
            description: '',
            values: values,
          } as IMetaDataTableData;
        }
        const { type, values } = value;
        const valueArr = values.map(([v]) => v.toString());
        return {
          field: key,
          valueType: type,
          description: '',
          values: valueArr,
        } as IMetaDataTableData;
      },
    );
    return res;
  },

  JSONToMetaDataTableData(
    data: Record<string, string | string[]>,
  ): IMetaDataTableData[] {
    return Object.entries(data).map(([key, value]) => {
      let thisValue = [] as string[];
      if (value && Array.isArray(value)) {
        thisValue = value;
      } else if (value && typeof value === 'string') {
        thisValue = [value];
      } else if (value && typeof value === 'object') {
        thisValue = [JSON.stringify(value)];
      } else if (value) {
        thisValue = [value.toString()];
      }

      return {
        field: key,
        description: '',
        values: thisValue,
      } as IMetaDataTableData;
    });
  },

  // upsertMetadataTableData applies one values-dialog confirmation to the table.
  // An add appends and an edit replaces at its index, so a confirmation replaces
  // the field's value list rather than merging into it: the write the modal sends
  // is the whole field, and merging would keep a value the reader removed.
  upsertMetadataTableData(
    data: IMetaDataTableData[],
    index: number,
    row: IMetaDataTableData,
  ): IMetaDataTableData[] {
    const next =
      index >= data.length
        ? [...data, row]
        : data.map((item, i) => (i === index ? row : item));

    // One row per field name, and the row just confirmed is the newest statement
    // about its name - so it takes the name over wherever it sits. Keeping the
    // later row instead (the previous rule) dropped the edit when a rename landed
    // on a name an earlier row already had: the values the reader had just typed
    // vanished, while the write they queued still went to the server.
    const confirmedAt = index >= data.length ? next.length - 1 : index;
    const result: IMetaDataTableData[] = [];
    const positionByName = new Map<string, number>();
    next.forEach((item, i) => {
      const position = positionByName.get(item.field);
      if (i === confirmedAt) {
        if (position === undefined) {
          positionByName.set(item.field, result.length);
          result.push(item);
        } else {
          // The name is already there (another row, or the one being edited): the
          // confirmed values replace that row's, and the row's own slot is dropped
          // so the table keeps one row per name.
          result[position] = item;
        }
        return;
      }
      if (position !== undefined) return;
      positionByName.set(item.field, result.length);
      result.push(item);
    });
    return result;
  },

  tableDataToMetaDataJSON(data: IMetaDataTableData[]): IMetaDataReturnJSONType {
    return data.reduce<IMetaDataReturnJSONType>((pre, cur) => {
      pre[cur.field] = cur.values;
      return pre;
    }, {});
  },

  tableDataToMetaDataSettingJSON(
    data: IMetaDataTableData[],
  ): IMetaDataReturnJSONSettings {
    return data.map((item) => {
      return {
        key: item.field,
        type: item.valueType?.toLowerCase(),
        ...(item.valueType === metadataValueTypeEnum.time && item.timePrecision
          ? { time_precision: item.timePrecision }
          : {}),
        description: item.description,
        enum: item.restrictDefinedValues === false ? [] : item.values,
      };
    });
  },

  metaDataSettingJSONToMetaDataTableData(
    data: IMetaDataReturnJSONSettings,
  ): IMetaDataTableData[] {
    if (!data) return [];
    if (Array.isArray(data)) {
      return data.map((item) => {
        return {
          field: item.key,
          description: item.description,
          values: item.enum || [],
          restrictDefinedValues: !!item.enum?.length,
          valueType: item.type || DEFAULT_VALUE_TYPE,
          ...(item.time_precision
            ? { timePrecision: item.time_precision }
            : {}),
        } as IMetaDataTableData;
      });
    }
    const properties = data.properties || {};
    return Object.entries(properties).map(([key, property]) => {
      const valueType = property.type || 'string';
      const values = property.enum || property.items?.enum || [];
      return {
        field: key,
        description: property.description || '',
        values,
        restrictDefinedValues: !!values.length,
        valueType,
      } as IMetaDataTableData;
    });
  },
};

export const useMetadataOperations = () => {
  const [operations, setOperations] = useState<MetadataOperations>({
    deletes: [],
    updates: [],
  });
  // const operationsRef = useRef(operations);

  const addDeleteRow = useCallback((key: string) => {
    setOperations((prev) => ({
      // A field that is going away makes every value edit queued for it moot.
      // Sending both would leave the outcome to the order the server applies
      // them in, which the client never promised; one whole-field delete says
      // exactly what the reader did.
      updates: prev.updates.filter((update) => update.key !== key),
      deletes: [...prev.deletes.filter((item) => item.key !== key), { key }],
    }));
  }, []);

  const addDeleteBatch = useCallback((keys: string[]) => {
    setOperations((prev) => ({
      updates: prev.updates.filter((update) => !keys.includes(update.key)),
      deletes: [
        ...prev.deletes.filter((item) => !keys.includes(item.key)),
        ...keys.map((key) => ({ key })),
      ],
    }));
  }, []);

  const addDeleteValue = useCallback((key: string, value: string) => {
    setOperations((prev) => ({
      // The value is being removed, so an edit that replaced it has nothing left
      // to replace: keeping both would send an update and a delete for one value.
      updates: prev.updates.filter(
        (update) => !(update.key === key && update.match === value),
      ),
      deletes: [
        ...prev.deletes.filter(
          (item) => !(item.key === key && item.value === value),
        ),
        { key, value },
      ],
    }));
  }, []);

  const addUpdateValue = useCallback(
    (
      key: string,
      originalValue: string,
      newValue: string | string[],
      type?: MetadataValueType,
    ) => {
      let newValuesRes: string | string[];
      if (type !== metadataValueTypeEnum['list']) {
        if (Array.isArray(newValue) && newValue.length > 0) {
          newValuesRes = newValue[0];
        } else {
          newValuesRes = newValue;
        }
      } else {
        newValuesRes = newValue;
      }
      // A blank is never a write: the server reads it as "drop this key". The
      // editors refuse one first; this is the last guard.
      if (isBlankMetadataValue(newValuesRes)) {
        return;
      }
      setOperations((prev) => {
        // A full-field write (match '' - a new field or a type change) replaces
        // whatever was queued for the field, including an earlier per-value edit
        // carrying the old type.
        let updatedUpdates =
          originalValue === ''
            ? prev.updates.filter((update) => update.key !== key)
            : [...prev.updates];
        const existsIndex = prev.updates.findIndex(
          (update) =>
            update.key === key &&
            update.match === originalValue &&
            update.match !== '',
        );
        if (existsIndex > -1) {
          updatedUpdates[existsIndex] = {
            key,
            match: originalValue,
            value: newValuesRes,
            value_type: type || DEFAULT_VALUE_TYPE,
          };

          // operationsRef.current = updatedOperations;
        } else {
          updatedUpdates.push({
            key,
            match: originalValue,
            value: newValuesRes,
            value_type: type,
          });
        }
        updatedUpdates = updatedUpdates.reduce((pre, cur) => {
          if (
            !pre.some(
              (item) =>
                item.key === cur.key &&
                item.match === cur.match &&
                item.value === cur.value,
            )
          ) {
            pre.push(cur);
          }
          return pre;
        }, [] as UpdateOperation[]);

        const updatedOperations = {
          ...prev,
          updates: updatedUpdates,
          deletes:
            originalValue === ''
              ? prev.deletes.filter(
                  (item) => item.key !== key || item.value !== undefined,
                )
              : prev.deletes,
        };
        return updatedOperations;
      });
    },
    [],
  );

  const resetOperations = useCallback(() => {
    setOperations({
      deletes: [],
      updates: [],
    });
  }, []);

  return {
    // operationsRef,
    operations,
    addDeleteBatch,
    addDeleteRow,
    addDeleteValue,
    addUpdateValue,
    resetOperations,
  };
};

export const useFetchMetaDataManageData = (
  type: MetadataType = MetadataType.Manage,
  documentIds?: string[],
) => {
  const { id } = useParams();

  const {
    data,
    isFetching: loading,
    refetch,
  } = useQuery<IMetaDataTableData[]>({
    queryKey: ['fetchMetaData', id, documentIds],
    enabled:
      !!id &&
      (type === MetadataType.Manage || type === MetadataType.UpdateSingle),
    initialData: [],
    gcTime: 1000,
    queryFn: async () => {
      const { data } = await getMetaDataService({
        kb_id: id as string,
        doc_ids: documentIds,
      });
      if (data?.data?.summary) {
        const res = util.changeToMetaDataTableData(data.data.summary);
        return res;
      }
      return [];
    },
  });
  return {
    data,
    loading,
    refetch,
  };
};

const fetchTypeList = [MetadataType.Manage, MetadataType.UpdateSingle];
export const useManageMetaDataModal = (
  metaData: IMetaDataTableData[] = [],
  type: MetadataType = MetadataType.Manage,
  otherData?: Record<string, any>,
  documentIds?: string[],
  isLocalSave = false,
) => {
  const { id } = useParams();
  const { t } = useTranslation();
  const { data, loading } = useFetchMetaDataManageData(type, documentIds);
  // Local-save callers (the agent extractor form) are not on a dataset route;
  // skip the dataset-detail fetch the built-in metadata hook would otherwise
  // make with the current route id.
  const { saveBuiltinMetadata } = useSaveBuiltinMetadata({
    enabled: !isLocalSave,
  });

  const [tableData, setTableData] = useState<IMetaDataTableData[]>(metaData);
  // Why the last write was refused, e.g. a value type the dataset already
  // declared differently. Shown inside the modal, above its Save button, so the
  // reason sits next to the edit that caused it instead of in a corner toast.
  const [saveError, setSaveError] = useState('');
  const queryClient = useQueryClient();
  // The write already on its way, if any. The dataset history records one version
  // per metadata write, and a second request sent while the first is in flight
  // reads the metadata before that write lands: both then find a change and one
  // edit ends up as two versions. A save that arrives now waits for this promise.
  const inFlightSaveRef = useRef<Promise<boolean> | null>(null);
  const {
    // operationsRef,
    operations,
    addDeleteRow,
    addDeleteBatch,
    addDeleteValue,
    addUpdateValue,
    resetOperations,
  } = useMetadataOperations();

  useEffect(() => {
    if (fetchTypeList.includes(type)) {
      if (data) {
        setTableData(data);
      } else {
        setTableData([]);
      }
    }
  }, [data, type]);

  useEffect(() => {
    if (!fetchTypeList.includes(type)) {
      if (metaData) {
        setTableData(metaData);
      } else {
        setTableData([]);
      }
    }
  }, [metaData, type]);

  const handleDeleteSingleValue = useCallback(
    (field: string, value: string) => {
      addDeleteValue(field, value);

      setTableData((prevTableData) => {
        const newTableData = prevTableData.map((item) => {
          if (item.field === field) {
            return {
              ...item,
              values: item.values.filter((v) => v !== value),
            };
          }
          return item;
        });
        return newTableData;
      });
    },
    [addDeleteValue],
  );

  const handleDeleteSingleRow = useCallback(
    (field: string) => {
      addDeleteRow(field);
      setTableData((prevTableData) => {
        const newTableData = prevTableData.filter(
          (item) => item.field !== field,
        );
        return newTableData;
      });
    },
    [addDeleteRow],
  );

  const handleDeleteBatchRow = useCallback(
    (fields: string[]) => {
      addDeleteBatch(fields);
      setTableData((prevTableData) => {
        const newTableData = prevTableData.filter(
          (item) => !fields.includes(item.field),
        );
        return newTableData;
      });
    },
    [addDeleteBatch],
  );

  const handleSaveManage = useCallback(
    async (callback: () => void): Promise<boolean> => {
      // One write at a time: the values dialog and the modal's Save are two
      // triggers for the same operations, and a write that overlaps the one it
      // repeats is what turns one edit into two versions.
      //
      // A save that arrives while one is in flight waits for it instead of being
      // dropped: its own operations are the newer ones, so dropping them loses the
      // edit that triggered it, and closing the modal on its way out would hide a
      // failure of the write it waited on.
      //
      // The queue is a chain, not a barrier: this save waits for the one it found
      // in flight and immediately becomes the one the next save waits for. Waiting
      // outside the promise would let two saves that both found the same write
      // resume together and send their requests side by side - the overlap this
      // exists to prevent.
      const previous = inFlightSaveRef.current;
      const write = (async () => {
        if (previous) {
          await previous.catch(() => false);
        }
        setSaveError('');
        try {
          const { data: res } = await updateDocumentsMetadata({
            dataset_id: id as string,
            selector: { document_ids: documentIds },
            updates: operations.updates,
            deletes: operations.deletes,
            skipGlobalErrorNotification: true,
          });
          if (res.code === 0) {
            queryClient.invalidateQueries({
              queryKey: [DocumentApiAction.FetchDocumentList],
            });
            resetOperations();
            message.success(t('message.operated'));
            callback();
            return true;
          }
          setSaveError(res.message || t('message.hint'));
          return false;
        } catch (error) {
          // Transport failures reach this point as a rejection; the response
          // interceptor already renders the HTTP-level detail, so keep the
          // message the user can act on and leave the modal open to retry.
          setSaveError((error as Error)?.message || t('message.hint'));
          return false;
        }
      })();
      inFlightSaveRef.current = write;
      try {
        return await write;
      } finally {
        if (inFlightSaveRef.current === write) {
          inFlightSaveRef.current = null;
        }
      }
    },
    [operations, id, t, queryClient, resetOperations, documentIds],
  );

  const clearSaveError = useCallback(() => {
    setSaveError('');
  }, []);

  // const handleSaveUpdateSingle = useCallback(
  //   async (callback: () => void) => {
  //     const reqData = util.tableDataToMetaDataJSON(tableData);
  //     if (otherData?.id) {
  //       const ret = await setDocumentMeta({
  //         documentId: otherData?.id,
  //         meta: JSON.stringify(reqData),
  //       });
  //       if (ret === 0) {
  //         // message.success(t('message.success'));
  //         callback();
  //       }
  //     }
  //   },
  //   [tableData, otherData, setDocumentMeta],
  // );

  const handleSaveSettings = useCallback(
    async (callback: () => void, builtInMetadata?: IBuiltInMetadataItem[]) => {
      const data = util.tableDataToMetaDataSettingJSON(tableData);
      if (isLocalSave) {
        callback?.();
      } else {
        const { data: res } = await kbUpdateMetaData(id || '', {
          metadata: data,
          builtInMetadata: builtInMetadata || [],
        });
        if (res.code === 0) {
          message.success(t('message.operated'));
          callback?.();
        }
      }
      return {
        metadata: data,
        builtInMetadata: builtInMetadata || [],
      };
    },
    [tableData, t, id, isLocalSave],
  );

  const handleSaveSingleFileSettings = useCallback(
    async (callback: () => void, builtInMetadata?: IBuiltInMetadataItem[]) => {
      const data = util.tableDataToMetaDataSettingJSON(tableData);
      if (otherData?.documentId) {
        const { data: res } = await updateDocumentMetaDataConfig({
          kb_id: id || '',
          doc_id: otherData.documentId,
          data: { metadata: data, builtInMetadata: builtInMetadata || [] },
        });
        if (res.code === 0) {
          message.success(t('message.operated'));
          callback?.();
        }
      }

      return {
        metadata: data,
        builtInMetadata: builtInMetadata || [],
      };
    },
    [tableData, t, otherData, id],
  );

  const handleSave = useCallback(
    async ({
      callback,
      builtInMetadata,
    }: {
      callback: () => void;
      builtInMetadata?: IBuiltInMetadataItem[];
    }) => {
      switch (type) {
        case MetadataType.UpdateSingle: {
          // Two requests make this save: the metadata write and the built-in
          // fields. Closing the modal from the first one hides whatever the second
          // answers, and not awaiting the first reports a save before it landed.
          const saved = await handleSaveManage(() => {});
          if (!saved) {
            return;
          }
          try {
            await saveBuiltinMetadata({
              kbId: id,
              documentId: documentIds?.[0],
              builtInMetadata,
              metadata: util.tableDataToMetaDataSettingJSON(tableData),
            });
          } catch (error) {
            setSaveError((error as Error)?.message || t('message.hint'));
            return;
          }
          callback();
          break;
        }
        case MetadataType.Manage:
          await handleSaveManage(callback);
          break;
        case MetadataType.Setting:
          return handleSaveSettings(callback, builtInMetadata);

        case MetadataType.SingleFileSetting:
          return handleSaveSingleFileSettings(callback, builtInMetadata);
        default:
          await handleSaveManage(callback);
          break;
      }
    },
    [
      id,
      documentIds,
      tableData,
      handleSaveManage,
      type,
      t,
      saveBuiltinMetadata,
      // handleSaveUpdateSingle,
      handleSaveSettings,
      handleSaveSingleFileSettings,
    ],
  );

  return {
    tableData,
    setTableData,
    handleDeleteSingleValue,
    handleDeleteSingleRow,
    handleDeleteBatchRow,
    loading,
    handleSave,
    addUpdateValue,
    addDeleteValue,
    saveError,
    clearSaveError,
  };
};

export const useManageMetadata = () => {
  const [tableData, setTableData] = useState<IMetaDataTableData[]>([]);
  const [config, setConfig] = useState<ShowManageMetadataModalProps>(
    {} as ShowManageMetadataModalProps,
  );
  const {
    visible: manageMetadataVisible,
    showModal,
    hideModal: hideManageMetadataModal,
  } = useSetModalState();
  const showManageMetadataModal = useCallback(
    (config?: ShowManageMetadataModalProps) => {
      const { metadata } = config || {};
      if (metadata) {
        setTableData(metadata);
      }
      if (config) {
        setConfig(config);
      }
      showModal();
    },
    [showModal],
  );
  return {
    manageMetadataVisible,
    showManageMetadataModal,
    hideManageMetadataModal,
    tableData,
    config,
  };
};

export const useOperateData = ({
  rowSelection,
  list,
  handleDeleteBatchRow,
}: {
  rowSelection: RowSelectionState;
  list: IMetaDataTableData[];
  handleDeleteBatchRow: (keys: string[]) => void;
}) => {
  const mapList = useMemo(() => {
    return list.map((x) => {
      return { ...x, id: x.field };
    });
  }, [list]);
  const { selectedIds: selectedRowKeys } = useSelectedIds(
    rowSelection,
    mapList,
  );
  // const handleDelete = useCallback(() => {
  //   console.log('rowSelection', rowSelection);
  // }, [rowSelection]);

  const handleDelete = useCallback(() => {
    const deletedKeys = selectedRowKeys.filter((x) =>
      mapList.some((y) => y.id === x),
    );
    handleDeleteBatchRow(deletedKeys);
    return;
  }, [selectedRowKeys, mapList, handleDeleteBatchRow]);
  return { handleDelete };
};
