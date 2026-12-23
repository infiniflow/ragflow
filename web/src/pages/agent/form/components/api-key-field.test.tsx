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

import { Form } from '@/components/ui/form';
import { render, screen } from '@testing-library/react';
import { useForm } from 'react-hook-form';
import { ApiKeyField } from './api-key-field';

jest.mock('i18next', () => ({
  ...jest.requireActual('i18next'),
  t: (key: string) => key,
}));

function Harness({ required }: { required?: boolean }) {
  const form = useForm({ defaultValues: { api_key: '' } });
  return (
    <Form {...form}>
      <ApiKeyField placeholder="key" required={required} />
    </Form>
  );
}

describe('ApiKeyField', () => {
  it('exposes the required state on the input', () => {
    render(<Harness required />);
    expect(screen.getByPlaceholderText('key')).toHaveAttribute(
      'aria-required',
      'true',
    );
  });

  it('omits aria-required when the field is optional', () => {
    render(<Harness />);
    expect(screen.getByPlaceholderText('key')).not.toHaveAttribute(
      'aria-required',
    );
  });
});
