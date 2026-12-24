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

import { act, renderHook } from '@testing-library/react';
import { createInstance } from 'i18next';
import { initReactI18next } from 'react-i18next';
import { MetadataType, metadataValueTypeEnum } from '../../constant';
import type { IManageValuesProps, IMetaDataTableData } from '../../interface';
import { useManageValues } from '../use-manage-values-modal';

beforeAll(async () => {
  await createInstance()
    .use(initReactI18next)
    .init({ lng: 'en', resources: { en: { translation: {} } } });
});

function makeProps(
  overrides: Partial<IManageValuesProps> = {},
): IManageValuesProps {
  const data: IMetaDataTableData = {
    field: '',
    description: '',
    values: [''],
    valueType: metadataValueTypeEnum.string,
  };
  return {
    title: '',
    visible: true,
    type: MetadataType.UpdateSingle,
    existsKeys: [],
    isEditField: true,
    isAddValue: true,
    isAddValueMode: true,
    isShowDescription: false,
    isShowValueSwitch: false,
    isShowType: true,
    isVerticalShowValue: true,
    data,
    onSave: jest.fn(),
    hideModal: jest.fn(),
    addUpdateValue: jest.fn(),
    addDeleteValue: jest.fn(),
    ...overrides,
  } as IManageValuesProps;
}

describe('useManageValues - add new metadata', () => {
  it('queues the typed value, not the pre-blur empty string', () => {
    const addUpdateValue = jest.fn();
    const props = makeProps({ addUpdateValue });

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleChange('field', 'user_name');
      result.current.handleValueChange(0, 'Employee', false);
    });

    expect(result.current.metaData.values).toEqual(['']);
    expect(result.current.tempValues).toEqual(['Employee']);

    act(() => {
      result.current.handleSave();
    });

    expect(addUpdateValue).toHaveBeenCalledTimes(1);
    const [, , queuedValues] = addUpdateValue.mock.calls[0];
    expect(queuedValues).toEqual(['Employee']);
  });

  it('still passes the typed value when the blur did fire first', () => {
    const addUpdateValue = jest.fn();
    const props = makeProps({ addUpdateValue });

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleChange('field', 'user_name');
      result.current.handleValueChange(0, 'Employee', false);
      result.current.handleValueBlur();
    });

    act(() => {
      result.current.handleSave();
    });

    expect(addUpdateValue).toHaveBeenCalledTimes(1);
    const [, , queuedValues] = addUpdateValue.mock.calls[0];
    expect(queuedValues).toEqual(['Employee']);
  });
});

describe('useManageValues - duplicate field name guard', () => {
  it('blocks save when field name already exists in Setting mode', () => {
    const addUpdateValue = jest.fn();
    const onSave = jest.fn();
    const props = makeProps({
      type: MetadataType.Setting,
      existsKeys: ['author'],
      addUpdateValue,
      onSave,
    });

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleChange('field', 'author');
      result.current.handleValueChange(0, 'Alice', false);
    });

    expect(result.current.valueError.field).not.toBe('');

    act(() => {
      result.current.handleSave();
    });

    expect(addUpdateValue).not.toHaveBeenCalled();
    expect(onSave).not.toHaveBeenCalled();
  });

  it('flags the duplicate field name in UpdateSingle mode (save guard is Setting-only)', () => {
    const addUpdateValue = jest.fn();
    const onSave = jest.fn();
    const props = makeProps({
      type: MetadataType.UpdateSingle,
      existsKeys: ['author'],
      addUpdateValue,
      onSave,
    });

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleChange('field', 'author');
      result.current.handleValueChange(0, 'Alice', false);
    });

    // The warning is surfaced to the user in every mode...
    expect(result.current.valueError.field).not.toBe('');

    // ...but only Setting mode hard-blocks save on it; other modes proceed.
    act(() => {
      result.current.handleSave();
    });

    expect(addUpdateValue).toHaveBeenCalled();
  });

  it('flags the duplicate field name in Manage mode (save guard is Setting-only)', () => {
    const addUpdateValue = jest.fn();
    const props = makeProps({
      type: MetadataType.Manage,
      existsKeys: ['tag'],
      addUpdateValue,
    });

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleChange('field', 'tag');
      result.current.handleValueChange(0, 'blue', false);
    });

    expect(result.current.valueError.field).not.toBe('');

    act(() => {
      result.current.handleSave();
    });

    // Manage mode does not gate save on the field error, so the queue still runs.
    expect(addUpdateValue).toHaveBeenCalled();
  });

  it.each([MetadataType.Manage, MetadataType.UpdateSingle])(
    'refuses to write a blank value in document metadata (type %s)',
    (type) => {
      // A blank is read by the API as "drop this key", so an empty row would
      // delete the field instead of editing it: the save has to be refused.
      const addUpdateValue = jest.fn();
      const onSave = jest.fn();
      const props = makeProps({ type, addUpdateValue, onSave });

      const { result } = renderHook(() => useManageValues(props));

      act(() => {
        result.current.handleChange('field', 'author');
        result.current.handleValueChange(0, '   ', false);
        result.current.handleSave();
      });

      expect(addUpdateValue).not.toHaveBeenCalled();
      expect(onSave).not.toHaveBeenCalled();
      // Explained on the line above Confirm, not as a toast.
      expect(result.current.saveError).not.toBe('');
    },
  );

  it.each([MetadataType.Manage, MetadataType.UpdateSingle])(
    'drops the inline save error once the value is typed (type %s)',
    (type) => {
      const props = makeProps({
        type,
        addUpdateValue: jest.fn(),
        onSave: jest.fn(),
      });

      const { result } = renderHook(() => useManageValues(props));

      act(() => {
        result.current.handleChange('field', 'author');
        result.current.handleSave();
      });

      expect(result.current.saveError).not.toBe('');

      act(() => {
        result.current.handleValueChange(0, 'Alice', false);
      });

      expect(result.current.saveError).toBe('');
    },
  );

  it('allows an empty value list in the field settings modes', () => {
    // A declared field may have no preset values; only document metadata cannot
    // hold a blank.
    const addUpdateValue = jest.fn();
    const props = makeProps({
      type: MetadataType.Setting,
      addUpdateValue,
    });

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleChange('field', 'author');
      result.current.handleSave();
    });

    expect(addUpdateValue).toHaveBeenCalled();
  });

  it('clears the field error once the user picks a non-conflicting name', () => {
    const props = makeProps({
      type: MetadataType.UpdateSingle,
      existsKeys: ['author'],
    });

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleChange('field', 'author');
    });
    expect(result.current.valueError.field).not.toBe('');

    act(() => {
      result.current.handleChange('field', 'reviewer');
    });
    expect(result.current.valueError.field).toBe('');
  });
});

describe('useManageValues - edit existing metadata', () => {
  it.each([
    metadataValueTypeEnum.string,
    metadataValueTypeEnum.time,
    metadataValueTypeEnum.number,
  ])('queues the complete list when converting a %s field', (valueType) => {
    const addUpdateValue = jest.fn();
    const addDeleteValue = jest.fn();
    const props = makeProps({
      isAddValueMode: false,
      addUpdateValue,
      addDeleteValue,
      data: { field: 'field', description: '', values: ['old'], valueType },
    });
    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleChange('valueType', metadataValueTypeEnum.list);
      result.current.handleClearValues();
    });
    act(() => result.current.handleValueChange(0, 'first'));
    act(() => result.current.handleValueBlur());
    act(() => result.current.handleAddValue());
    act(() => result.current.handleValueChange(1, 'discard'));
    act(() => result.current.handleDelete(1));
    act(() => result.current.handleAddValue());
    act(() => result.current.handleValueChange(1, 'second'));
    act(() => result.current.handleValueBlur());
    expect(addUpdateValue).not.toHaveBeenCalled();
    expect(addDeleteValue).not.toHaveBeenCalled();

    act(() => result.current.handleSave());
    expect(addUpdateValue).toHaveBeenCalledTimes(1);
    expect(addUpdateValue).toHaveBeenCalledWith(
      'field',
      '',
      ['first', 'second'],
      metadataValueTypeEnum.list,
    );
  });

  it('queues per-row updates on blur and does not call addUpdateValue on save', () => {
    const addUpdateValue = jest.fn();
    const props = makeProps({
      isAddValueMode: false,
      addUpdateValue,
      data: {
        field: 'author',
        description: '',
        values: ['Alice', 'Bob'],
        valueType: metadataValueTypeEnum.string,
      },
    });

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleValueChange(0, 'Alicia', false);
    });
    act(() => {
      result.current.handleValueBlur();
    });

    expect(addUpdateValue).toHaveBeenCalledTimes(1);
    expect(addUpdateValue.mock.calls[0][0]).toBe('author');
    expect(addUpdateValue.mock.calls[0][1]).toBe('Alice');
    expect(addUpdateValue.mock.calls[0][2]).toBe('Alicia');

    act(() => {
      result.current.handleSave();
    });

    expect(addUpdateValue).toHaveBeenCalledTimes(1);
  });

  it('treats indices beyond the original list as new additions on blur', () => {
    const addUpdateValue = jest.fn();
    const props = makeProps({
      isAddValueMode: false,
      addUpdateValue,
      data: {
        field: 'author',
        description: '',
        values: ['Alice'],
        valueType: metadataValueTypeEnum.string,
      },
    });

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleAddValue();
    });
    act(() => {
      result.current.handleValueChange(1, 'Carol', false);
    });
    act(() => {
      result.current.handleValueBlur();
    });

    const newAdditionCall = addUpdateValue.mock.calls.find(
      (call) => call[1] === '',
    );
    expect(newAdditionCall).toBeDefined();
    expect(newAdditionCall?.[2]).toBe('Carol');
  });

  it('handleValueChange with isUpdate=true syncs to addUpdateValue immediately', () => {
    const addUpdateValue = jest.fn();
    const props = makeProps({
      isAddValueMode: false,
      addUpdateValue,
      data: {
        field: 'author',
        description: '',
        values: ['Alice'],
        valueType: metadataValueTypeEnum.string,
      },
    });

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleValueChange(0, 'Alicia', true);
    });

    expect(addUpdateValue).toHaveBeenCalled();
    expect(addUpdateValue.mock.calls[0][1]).toBe('Alice');
    expect(addUpdateValue.mock.calls[0][2]).toBe('Alicia');
  });
});

describe('useManageValues - duplicate value guard', () => {
  it('flags an error when a typed value collides with an existing temp value', () => {
    const props = makeProps({
      data: {
        field: 'author',
        description: '',
        values: ['Alice', ''],
        valueType: metadataValueTypeEnum.string,
      },
    });

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleValueChange(1, 'Alice', false);
    });

    expect(result.current.valueError.values).not.toBe('');
  });

  it('clears the value error once the duplicate is replaced with a unique value', () => {
    const props = makeProps({
      data: {
        field: 'author',
        description: '',
        values: ['Alice', ''],
        valueType: metadataValueTypeEnum.string,
      },
    });

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleValueChange(1, 'Alice', false);
    });
    expect(result.current.valueError.values).not.toBe('');

    act(() => {
      result.current.handleValueChange(1, 'Bob', false);
    });
    expect(result.current.valueError.values).toBe('');
  });
});

describe('useManageValues - delete and clear', () => {
  it('removes the value at the given index from both tempValues and metaData', () => {
    const addDeleteValue = jest.fn();
    const props = makeProps({
      isAddValueMode: false,
      addDeleteValue,
      data: {
        field: 'author',
        description: '',
        values: ['Alice', 'Bob', 'Carol'],
        valueType: metadataValueTypeEnum.string,
      },
    });

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleDelete(1);
    });

    expect(result.current.tempValues).toEqual(['Alice', 'Carol']);
    expect(result.current.metaData.values).toEqual(['Alice', 'Carol']);
    expect(addDeleteValue).toHaveBeenCalledWith('author', 'Bob');
  });

  it('handleClearValues default resets to a single empty input', () => {
    const props = makeProps({
      data: {
        field: 'author',
        description: '',
        values: ['Alice', 'Bob'],
        valueType: metadataValueTypeEnum.string,
      },
    });

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleClearValues();
    });

    expect(result.current.tempValues).toEqual(['']);
    expect(result.current.metaData.values).toEqual(['']);
  });

  it('handleClearValues with isClearInitialValues=true empties the values entirely', () => {
    const props = makeProps({
      data: {
        field: 'author',
        description: '',
        values: ['Alice', 'Bob'],
        valueType: metadataValueTypeEnum.string,
      },
    });

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleClearValues(true);
    });

    expect(result.current.tempValues).toEqual([]);
    expect(result.current.metaData.values).toEqual([]);
  });
});

describe('useManageValues - valueType change', () => {
  it('preserves existing values when switching valueType', () => {
    const props = makeProps({
      data: {
        field: 'author',
        description: '',
        values: ['Alice'],
        valueType: metadataValueTypeEnum.string,
      },
    });

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleChange('valueType', 'list');
    });

    expect(result.current.metaData.valueType).toBe('list');
    expect(result.current.metaData.values).toEqual(['Alice']);
  });

  it('falls back to string when valueType is set to an empty value', () => {
    const props = makeProps();

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleChange('valueType', undefined);
    });

    expect(result.current.metaData.valueType).toBe('string');
  });

  it('passes the chosen valueType through to addUpdateValue on save', () => {
    const addUpdateValue = jest.fn();
    const props = makeProps({ addUpdateValue });

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleChange('field', 'tags');
      result.current.handleChange('valueType', 'list');
      result.current.handleValueChange(0, 'tag-a', false);
    });

    act(() => {
      result.current.handleSave();
    });

    expect(addUpdateValue).toHaveBeenCalledTimes(1);
    const [, , , passedType] = addUpdateValue.mock.calls[0];
    expect(passedType).toBe('list');
  });
});

describe('useManageValues - add value row', () => {
  it('handleAddValue appends an empty slot to tempValues and metaData', () => {
    const props = makeProps({
      data: {
        field: 'author',
        description: '',
        values: ['Alice'],
        valueType: metadataValueTypeEnum.string,
      },
    });

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleAddValue();
    });

    expect(result.current.tempValues).toEqual(['Alice', '']);
    expect(result.current.metaData.values).toEqual(['Alice', '']);
  });

  it('deduplicates when handleAddValue would repeat an empty slot', () => {
    const props = makeProps();

    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleAddValue();
    });
    act(() => {
      result.current.handleAddValue();
    });

    expect(result.current.tempValues).toEqual(['']);
  });
});

describe('useManageValues - what the table receives', () => {
  beforeEach(() => {
    jest.useFakeTimers();
  });

  afterEach(() => {
    jest.useRealTimers();
  });

  it('hands back the typed values, not the pre-blur ones', () => {
    const onSave = jest.fn();
    const props = makeProps({ onSave });
    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleChange('field', 'user_name');
      result.current.handleValueChange(0, 'Employee', false);
    });

    expect(result.current.metaData.values).toEqual(['']);

    act(() => {
      result.current.handleSave();
    });
    // The write is deferred by a timer that only exists after the save state is
    // committed, so it has to be advanced in a following act.
    act(() => {
      jest.advanceTimersByTime(200);
    });

    expect(onSave).toHaveBeenCalledTimes(1);
    expect(onSave.mock.calls[0][0].values).toEqual(['Employee']);
  });

  it('saves once when the blur lands after the confirm', () => {
    // The blur updates metaData, which the save effect depends on: without a
    // proper cleanup that would schedule a second timer and hand the parent the
    // same confirmation twice.
    const onSave = jest.fn();
    const props = makeProps({ onSave });
    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleChange('field', 'user_name');
      result.current.handleValueChange(0, 'Employee', false);
    });
    act(() => {
      result.current.handleSave();
    });
    act(() => {
      result.current.handleValueBlur();
    });
    act(() => {
      jest.advanceTimersByTime(200);
    });

    expect(onSave).toHaveBeenCalledTimes(1);
    expect(onSave.mock.calls[0][0].values).toEqual(['Employee']);
  });

  it('deduplicates and trims the values it writes', () => {
    const onSave = jest.fn();
    const props = makeProps({ onSave });
    const { result } = renderHook(() => useManageValues(props));

    act(() => {
      result.current.handleChange('field', 'user_name');
      result.current.handleValueChange(0, ' Employee ', false);
    });
    act(() => {
      result.current.handleAddValue();
    });
    act(() => {
      result.current.handleValueChange(1, 'Employee', false);
    });

    act(() => {
      result.current.handleSave();
    });
    act(() => {
      jest.advanceTimersByTime(200);
    });

    expect(onSave).toHaveBeenCalledTimes(1);
    expect(onSave.mock.calls[0][0].values).toEqual(['Employee']);
  });
});
