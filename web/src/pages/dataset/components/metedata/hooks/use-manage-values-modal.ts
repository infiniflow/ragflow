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

import { useCallback, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  MetadataDeleteMap,
  MetadataType,
  metadataValueTypeEnum,
} from '../constant';
import { IManageValuesProps, IMetaDataTableData } from '../interface';
import message from '@/components/ui/message';

export const useManageValues = (props: IManageValuesProps) => {
  const {
    data,
    isAddValueMode,
    hideModal,
    onSave,
    addUpdateValue,
    addDeleteValue,
    existsKeys,
    type,
  } = props;
  const { t } = useTranslation();
  const [metaData, setMetaData] = useState<IMetaDataTableData>({
    ...data,
    valueType: data.valueType || metadataValueTypeEnum.string,
    values: data.values || [''],
  });
  const hasChangedType = metaData.valueType !== data.valueType;
  const [valueError, setValueError] = useState<Record<string, string>>({
    field: '',
    values: '',
  });
  // A refused save is explained on the last line above Confirm, not as a toast:
  // it belongs to the field being fixed (`valueError.values` is the
  // per-keystroke duplicate warning, a different thing).
  const [saveError, setSaveError] = useState('');
  const [deleteDialogContent, setDeleteDialogContent] = useState({
    visible: false,
    title: '',
    name: '',
    warnText: '',
    onOk: () => {},
    onCancel: () => {},
  });

  const [shouldSave, setShouldSave] = useState(false);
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

  // Use functional update to avoid closure issues
  const handleChange = useCallback(
    async (field: string, value: any) => {
      if (field === 'field' && existsKeys.includes(value)) {
        setValueError((prev) => {
          return {
            ...prev,
            field: MetadataDeleteMap(t)[type as MetadataType].warnFieldName,
            // type === MetadataType.Setting
            //   ? t('knowledgeDetails.metadata.fieldExists')
            //   : t('knowledgeDetails.metadata.fieldNameExists'),
          };
        });
      } else if (field === 'field' && !existsKeys.includes(value)) {
        setValueError((prev) => {
          return {
            ...prev,
            field: '',
          };
        });
      }
      setMetaData((prev) => {
        if (field === 'valueType') {
          const nextValueType = (value ||
            'string') as IMetaDataTableData['valueType'];

          // const supportsEnum = isMetadataValueTypeWithEnum(nextValueType);
          // if (!supportsEnum) {
          //   setTempValues([]);
          // }
          return {
            ...prev,
            valueType: nextValueType,
            values: prev.values || [],
            restrictDefinedValues: prev.restrictDefinedValues,
          };
        }
        const newMetadata = {
          ...prev,
          [field]: value,
        };
        return newMetadata;
      });
      return true;
    },
    [existsKeys, type, t],
  );

  // Maintain separate state for each input box
  const [tempValues, setTempValues] = useState<string[]>(['']);

  useEffect(() => {
    setTempValues([...data.values]);
    setMetaData({
      ...data,
      valueType: data.valueType || metadataValueTypeEnum.string,
    });
    setSaveError('');
  }, [data]);

  const handleHideModal = useCallback(() => {
    hideModal();
    setMetaData({} as IMetaDataTableData);
    setSaveError('');
  }, [hideModal]);

  // The row the confirm hands back to the table. It is captured here rather than
  // read from metaData when the timer fires, because metaData.values only follows
  // the input on blur: a Confirm click that races the blur would otherwise put the
  // pre-blur [''] in the table while the server got the typed value.
  const pendingRowRef = useRef<IMetaDataTableData | null>(null);

  const handleSave = useCallback(() => {
    if (type === MetadataType.Setting && valueError.field) {
      message.error(valueError.field);
      return;
    }
    // Document metadata cannot hold a blank: the server reads "" and [] as "drop
    // this key", so an empty row here would delete the field (or an entry) rather
    // than edit it. Clearing a value goes through the delete action instead.
    // The field *settings* modes are exempt - a declared field may have no
    // preset values.
    const isDocumentValueMode =
      type === MetadataType.Manage || type === MetadataType.UpdateSingle;
    let valuesToWrite: string[];
    if (isDocumentValueMode) {
      valuesToWrite = [...new Set(tempValues.map((value) => value.trim()))];
      if (
        valuesToWrite.length === 0 ||
        valuesToWrite.some((value) => value === '')
      ) {
        setSaveError(t('knowledgeDetails.metadata.valueRequired'));
        return;
      }
    } else {
      // Settings modes may keep an empty row, but not the same value twice: the
      // table row is what the settings JSON is built from.
      valuesToWrite = [...new Set(tempValues)];
    }
    setSaveError('');
    if (isAddValueMode || hasChangedType) {
      // tempValues, not metaData.values: the latter only syncs on input blur, so
      // a Confirm click that races the blur would queue the pre-blur [''].
      addUpdateValue(metaData.field, '', valuesToWrite, metaData.valueType);
    }
    // The table gets the same values the queue got, so the row a reader sees is
    // the write that was sent.
    pendingRowRef.current = { ...metaData, values: valuesToWrite };
    setShouldSave(true);
  }, [
    metaData,
    hasChangedType,
    tempValues,
    type,
    valueError,
    isAddValueMode,
    addUpdateValue,
    t,
  ]);

  useEffect(() => {
    if (!shouldSave) return;
    const timer = setTimeout(() => {
      const row = pendingRowRef.current ?? metaData;
      pendingRowRef.current = null;
      setShouldSave(false);
      onSave(row);
      handleHideModal();
    }, 100);
    // A blur that lands after the click re-renders this effect (metaData is a
    // dependency); without the cleanup that would schedule a second timer, and the
    // parent would receive the same confirmation twice.
    return () => clearTimeout(timer);
  }, [shouldSave, onSave, handleHideModal, metaData]);

  // Handle blur event, synchronize to main state
  const handleValueBlur = useCallback(
    (values?: string[]) => {
      const newValues = values || tempValues;
      if (data.values.length > 0 && !isAddValueMode && !hasChangedType) {
        newValues.forEach((newValue, index) => {
          if (index < data.values.length) {
            const originalValue = data.values[index];
            if (originalValue !== newValue) {
              addUpdateValue(
                metaData.field,
                originalValue,
                newValue,
                metaData.valueType,
              );
            }
          } else {
            if (newValue) {
              addUpdateValue(metaData.field, '', newValue, metaData.valueType);
            }
          }
        });
      }
      handleChange('values', [...new Set([...newValues])]);
    },
    [
      handleChange,
      tempValues,
      metaData,
      data,
      addUpdateValue,
      isAddValueMode,
      hasChangedType,
    ],
  );

  // Handle value changes, only update temporary state
  const handleValueChange = useCallback(
    (index: number, value: string, isUpdate: boolean = false) => {
      setSaveError('');
      setTempValues((prev) => {
        if (prev.includes(value)) {
          setValueError((prev) => {
            return {
              ...prev,
              values: MetadataDeleteMap(t)[type as MetadataType].warnValueName,
              // t('knowledgeDetails.metadata.valueExists'),
            };
          });
        } else {
          setValueError((prev) => {
            return {
              ...prev,
              values: '',
            };
          });
        }
        const newValues = [...prev];
        newValues[index] = value;
        if (isUpdate) {
          handleValueBlur(newValues);
        }
        return newValues;
      });
    },
    [t, type, handleValueBlur],
  );

  // Handle delete operation
  const handleDelete = useCallback(
    (index: number) => {
      setSaveError('');
      if (!isAddValueMode && !hasChangedType) {
        addDeleteValue(metaData.field, tempValues[index]);
      }
      setTempValues((prev) => {
        const newTempValues = [...prev];
        newTempValues.splice(index, 1);
        return newTempValues;
      });

      // Synchronize to main state
      setMetaData((prev) => {
        const newMetaDataValues = [...prev.values];
        newMetaDataValues.splice(index, 1);
        return {
          ...prev,
          values: newMetaDataValues,
        };
      });
    },
    [
      addDeleteValue,
      hasChangedType,
      isAddValueMode,
      metaData.field,
      tempValues,
    ],
  );

  const handleClearValues = useCallback(
    (isClearInitialValues = false) => {
      setTempValues(isClearInitialValues ? [] : ['']);
      setMetaData((prev) => ({
        ...prev,
        values: isClearInitialValues ? [] : [''],
      }));
      setSaveError('');
    },
    [setTempValues, setMetaData],
  );

  const showDeleteModal = (item: string, callback: () => void) => {
    setDeleteDialogContent({
      visible: true,
      title: t('common.delete') + ' ' + t('knowledgeDetails.metadata.value'),
      name: item,
      warnText: MetadataDeleteMap(t)[type as MetadataType].warnValueText,
      onOk: () => {
        hideDeleteModal();
        callback();
      },
      onCancel: () => {
        hideDeleteModal();
      },
    });
  };

  // Handle adding new value
  const handleAddValue = useCallback(() => {
    setTempValues((prev) => [...new Set([...prev, ''])]);

    // Synchronize to main state
    setMetaData((prev) => ({
      ...prev,
      values: [...new Set([...prev.values, ''])],
    }));
    setSaveError('');
  }, []);

  return {
    metaData,
    handleClearValues,
    tempValues,
    valueError,
    saveError,
    deleteDialogContent,
    handleChange,
    handleValueChange,
    handleValueBlur,
    handleDelete,
    handleAddValue,
    showDeleteModal,
    handleSave,
    handleHideModal,
  };
};
