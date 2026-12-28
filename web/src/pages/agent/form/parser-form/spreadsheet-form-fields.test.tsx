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

import { render, screen } from '@testing-library/react';
import { FormProvider, useForm, useWatch } from 'react-hook-form';
import { SpreadsheetFormFields } from './spreadsheet-form-fields';

jest.mock('@/ee/components/spreadsheet-extension-fields', () => ({
  SpreadsheetExtensionFields: () => null,
}));

jest.mock('../../context', () => ({ useResourceTenantId: () => 'tenant-1' }));

function SpreadsheetForm() {
  const form = useForm({
    defaultValues: { setups: [{ fileFormat: 'spreadsheet' }] },
  });
  const setups = useWatch({ control: form.control, name: 'setups' });
  return (
    <FormProvider {...form}>
      <SpreadsheetFormFields prefix="setups.0" />
      <output data-testid="saved-setup">{JSON.stringify(setups[0])}</output>
    </FormProvider>
  );
}

it('does not expose a spreadsheet parser selector', () => {
  render(<SpreadsheetForm />);

  expect(screen.queryByText('flow.parserMethod')).toBeNull();
  expect(screen.queryByText('DeepDOC')).toBeNull();
  expect(screen.queryByText('TCADP Parser')).toBeNull();
  expect(JSON.parse(screen.getByTestId('saved-setup').textContent!)).toEqual({
    fileFormat: 'spreadsheet',
  });
});
