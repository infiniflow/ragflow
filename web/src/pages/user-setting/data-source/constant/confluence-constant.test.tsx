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

import { DynamicForm, type DynamicFormRef } from '@/components/dynamic-form';
import { TooltipProvider } from '@/components/ui/tooltip';
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react';
import type { TFunction } from 'i18next';
import { createRef } from 'react';
import { confluenceConstant } from './confluence-constant';

beforeAll(() => {
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

const translate = ((key: string) => key) as TFunction;
const usernameField = 'config.credentials.confluence_username';

const buildConfig = (isCloud: boolean, username = '') => ({
  is_cloud: isCloud,
  wiki_base: 'https://wiki.example.com',
  index_mode: 'everything',
  credentials: {
    confluence_username: username,
    confluence_access_token: 'placeholder-token',
  },
});

const renderForm = (config: ReturnType<typeof buildConfig>) => {
  const formRef = createRef<DynamicFormRef>();
  const onSubmit = jest.fn();
  render(
    <DynamicForm.Root
      ref={formRef}
      fields={confluenceConstant(translate)}
      defaultValues={{ config }}
      onSubmit={onSubmit}
    />,
    { wrapper: TooltipProvider },
  );
  return { formRef, onSubmit };
};

describe('Confluence data source username', () => {
  it('accepts a PAT with a blank username in Data Center mode', async () => {
    const config = buildConfig(false);
    const { formRef, onSubmit } = renderForm(config);

    await act(async () => {
      expect(await formRef.current?.trigger()).toBe(true);
    });
    act(() => formRef.current?.submit());
    await waitFor(() => {
      expect(onSubmit).toHaveBeenCalledWith(
        expect.objectContaining({ config: expect.objectContaining(config) }),
      );
    });
  });

  it('requires a username in Cloud mode', async () => {
    const { formRef } = renderForm(buildConfig(true, '  '));

    await act(async () => {
      expect(await formRef.current?.trigger(usernameField)).toBe(false);
    });

    act(() =>
      formRef.current?.reset({
        config: buildConfig(true, 'wiki-user@example.com'),
      }),
    );
    await act(async () => {
      expect(await formRef.current?.trigger()).toBe(true);
    });
  });

  it('clears the username error when Cloud mode is turned off', async () => {
    const { formRef } = renderForm(buildConfig(true));

    await act(async () => {
      expect(await formRef.current?.trigger(usernameField)).toBe(false);
    });
    expect(
      screen.getByText('setting.dataSourceValidationFieldRequired'),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('switch'));
    await waitFor(() => {
      expect(
        screen.queryByText('setting.dataSourceValidationFieldRequired'),
      ).not.toBeInTheDocument();
    });
  });
});
