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
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useForm } from 'react-hook-form';
import { TagFeatureItem } from './index';
import {
  transformTagFeaturesArrayToObject,
  transformTagFeaturesObjectToArray,
} from './utils';

jest.mock('@/hooks/use-knowledge-request', () => ({
  useFetchKnowledgeBaseConfiguration: () => ({}),
  useFetchTagListByKnowledgeIds: () => ({
    list: [],
    setKnowledgeIds: jest.fn(),
  }),
}));
jest.mock('@/components/originui/select-with-search', () => ({
  SelectWithSearch: () => null,
}));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

function TagForm({
  save,
}: {
  save: (weights: Record<string, number>) => void;
}) {
  const form = useForm({
    defaultValues: {
      tag_feas: transformTagFeaturesObjectToArray({ finance: 1 }),
    },
  });
  return (
    <Form {...form}>
      <form
        noValidate
        onSubmit={form.handleSubmit(({ tag_feas }) =>
          save(transformTagFeaturesArrayToObject(tag_feas)),
        )}
      >
        <TagFeatureItem />
        <button type="submit">Save</button>
      </form>
    </Form>
  );
}

it.each([0.25, 1, 4.75, 10])('submits weight %s unchanged', async (weight) => {
  const save = jest.fn();
  render(<TagForm save={save} />);
  const input = screen.getByPlaceholderText('knowledgeConfiguration.frequency');
  fireEvent.change(input, { target: { value: String(weight) } });
  expect(input).toBeValid();
  fireEvent.click(screen.getByText('Save'));
  await waitFor(() => expect(save).toHaveBeenCalledWith({ finance: weight }));
});

it.each(['0.25', '4.75', '.25', '0.005'])(
  'preserves each keystroke when entering %s',
  async (text) => {
    const save = jest.fn();
    render(<TagForm save={save} />);
    const input = screen.getByPlaceholderText<HTMLInputElement>(
      'knowledgeConfiguration.frequency',
    );
    fireEvent.input(input, { target: { value: '' } });
    expect(input.value).toBe('');
    for (const digit of text) {
      const next = input.value + digit;
      fireEvent.input(input, { target: { value: next } });
      expect(input.value).toBe(next);
    }
    fireEvent.click(screen.getByText('Save'));
    await waitFor(() =>
      expect(save).toHaveBeenCalledWith({ finance: Number(text) }),
    );
  },
);

it.each(['', '.', '-1', '0', '10.1', '0x2', '1.2.3'])(
  'rejects weight %s',
  async (weight) => {
    const save = jest.fn();
    render(<TagForm save={save} />);
    const input = screen.getByPlaceholderText(
      'knowledgeConfiguration.frequency',
    );
    fireEvent.change(input, { target: { value: String(weight) } });
    fireEvent.click(screen.getByText('Save'));
    await waitFor(() => expect(input).toHaveAttribute('aria-invalid', 'true'));
    expect(save).not.toHaveBeenCalled();
  },
);
