import message from '@/components/ui/message';
import { useSaveBuiltinMetadata } from '@/ee/pages/dataset/components/metedata/hooks/use-save-builtin-metadata';
import { useSetModalState } from '@/hooks/common-hooks';
import { useSelectedIds } from '@/hooks/logic-hooks/use-row-selection';
import { DocumentApiAction, DocumentKeys } from '@/hooks/document-query-keys';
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
        description: item.description,
        enum: item.values,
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
      ...prev,
      deletes: [...prev.deletes, { key }],
    }));
  }, []);

  const addDeleteBatch = useCallback((keys: string[]) => {
    setOperations((prev) => ({
      ...prev,
      deletes: [...prev.deletes, ...keys.map((key) => ({ key }))],
    }));
  }, []);

  const addDeleteValue = useCallback((key: string, value: string) => {
    setOperations((prev) => ({
      ...prev,
      deletes: [...prev.deletes, { key, value }],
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
      setOperations((prev) => {
        let updatedUpdates = [...prev.updates];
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
            valueType: type || DEFAULT_VALUE_TYPE,
          };

          // operationsRef.current = updatedOperations;
        } else {
          updatedUpdates.push({
            key,
            match: originalValue,
            value: newValuesRes,
            valueType: type,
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
  const queryClient = useQueryClient();
  // Whether a write is already on its way. The dataset history records one
  // version per metadata write, and a second request sent while the first is in
  // flight reads the metadata before that write lands: both then find a change
  // and one edit ends up as two versions.
  const savingRef = useRef(false);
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
    async (callback: () => void) => {
      // One write at a time: the values dialog and the modal's Save are two
      // triggers for the same operations, and a write that overlaps the one it
      // repeats is what turns one edit into two versions.
      if (savingRef.current) {
        // The in-flight write carries these operations already, so the promise
        // the caller awaits has nothing left to send. Close the dialog as the
        // finished write would.
        callback();
        return;
      }
      savingRef.current = true;
      try {
        const { data: res } = await updateDocumentsMetadata({
          dataset_id: id as string,
          selector: { document_ids: documentIds },
          updates: operations.updates,
          deletes: operations.deletes,
        });
        if (res.code === 0) {
          queryClient.invalidateQueries({
            queryKey: [DocumentApiAction.FetchDocumentList],
          });
          // The metadata facet moved; the filter's counts reload on its next
          // open.
          queryClient.invalidateQueries({
            queryKey: DocumentKeys.allFilters(),
            refetchType: 'none',
          });
          resetOperations();
          message.success(t('message.operated'));
          callback();
        }
      } finally {
        savingRef.current = false;
      }
    },
    [operations, id, t, queryClient, resetOperations, documentIds],
  );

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
        case MetadataType.UpdateSingle:
          // handleSaveUpdateSingle(callback);
          handleSaveManage(callback);
          await saveBuiltinMetadata({
            kbId: id,
            documentId: documentIds?.[0],
            builtInMetadata,
            metadata: util.tableDataToMetaDataSettingJSON(tableData),
          });
          break;
        case MetadataType.Manage:
          handleSaveManage(callback);
          break;
        case MetadataType.Setting:
          return handleSaveSettings(callback, builtInMetadata);

        case MetadataType.SingleFileSetting:
          return handleSaveSingleFileSettings(callback, builtInMetadata);
        default:
          handleSaveManage(callback);
          break;
      }
    },
    [
      id,
      documentIds,
      tableData,
      handleSaveManage,
      type,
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
