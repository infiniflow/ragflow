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
import { TooltipProvider } from '@/components/ui/tooltip';
import { fireEvent, render, screen } from '@testing-library/react';
import { useEffect } from 'react';
import { useForm } from 'react-hook-form';
import { SwitchFormField } from '../switch-form-field';

function Harness() {
  const form = useForm({ defaultValues: { flag: false } });
  return (
    <TooltipProvider>
      <Form {...form}>
        <SwitchFormField
          name="flag"
          label="Enable feature"
          tooltip="Explains the feature"
        />
      </Form>
    </TooltipProvider>
  );
}

function ErrorHarness() {
  const form = useForm({ defaultValues: { flag: false } });
  useEffect(() => {
    form.setError('flag', { type: 'required', message: 'Flag is required' });
  }, [form]);
  return (
    <TooltipProvider>
      <Form {...form}>
        <SwitchFormField name="flag" label="Enable feature" />
      </Form>
    </TooltipProvider>
  );
}

describe('SwitchFormField', () => {
  it('toggles the switch when the label text is clicked', () => {
    render(<Harness />);
    const switchEl = screen.getByRole('switch');
    expect(switchEl).toHaveAttribute('data-state', 'unchecked');

    fireEvent.click(screen.getByText('Enable feature'));

    expect(switchEl).toHaveAttribute('data-state', 'checked');
  });

  it('does not toggle the switch when the tooltip icon is clicked', () => {
    const { container } = render(<Harness />);
    const switchEl = screen.getByRole('switch');
    expect(switchEl).toHaveAttribute('data-state', 'unchecked');

    const icon = container.querySelector('svg.lucide');
    expect(icon).not.toBeNull();
    fireEvent.click(icon!);

    expect(switchEl).toHaveAttribute('data-state', 'unchecked');
  });

  it('renders the field error message', () => {
    render(<ErrorHarness />);

    expect(screen.getByText('Flag is required')).toBeInTheDocument();
  });
});
