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

import '@testing-library/jest-dom';
import { fireEvent, render, screen } from '@testing-library/react';
import { ReparseDialog } from './reparse-dialog';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/components/dynamic-form', () => {
  const react = jest.requireActual('react');
  const Root = react.forwardRef(
    (props: { defaultValues?: Record<string, unknown> }, ref: unknown) => {
      react.useImperativeHandle(ref, () => ({
        trigger: async () => true,
        submit: () => {},
        getValues: () => props.defaultValues ?? {},
        reset: () => {},
      }));
      return null;
    },
  );
  return { DynamicForm: { Root } };
});

describe('ReparseDialog', () => {
  it('disables actions and shows a spinner while loading', () => {
    const onConfirm = jest.fn();
    const onHide = jest.fn();

    render(
      <ReparseDialog
        visible
        loading
        handleOperationIconClick={onConfirm}
        hideModal={onHide}
      />,
    );

    const confirmBtn = screen.getByTestId('confirm-delete-dialog-confirm-btn');
    const cancelBtn = screen.getByTestId('confirm-delete-dialog-cancel-btn');

    expect(confirmBtn).toBeDisabled();
    expect(cancelBtn).toBeDisabled();
    expect(confirmBtn.querySelector('svg.animate-spin')).toBeInTheDocument();

    fireEvent.click(confirmBtn);
    fireEvent.click(cancelBtn);
    expect(onConfirm).not.toHaveBeenCalled();
    expect(onHide).not.toHaveBeenCalled();
  });

  it('submits delete=true when confirmed and not loading', async () => {
    const onConfirm = jest.fn();
    const onHide = jest.fn();

    render(
      <ReparseDialog
        visible
        loading={false}
        handleOperationIconClick={onConfirm}
        hideModal={onHide}
      />,
    );

    const confirmBtn = screen.getByTestId('confirm-delete-dialog-confirm-btn');
    expect(confirmBtn).not.toBeDisabled();
    expect(confirmBtn.querySelector('svg.animate-spin')).toBeNull();

    fireEvent.click(confirmBtn);
    await Promise.resolve();
    expect(onConfirm).toHaveBeenCalledWith({ delete: true, apply_kb: false });
  });
});
