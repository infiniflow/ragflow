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

import { TooltipProvider } from '@/components/ui/tooltip';
import { render, screen } from '@testing-library/react';
import { FormProvider, useForm } from 'react-hook-form';
import { ResourceGroupFormField } from './resource-group-form-field';

const mockUseResourceGroups = jest.fn();

jest.mock('@/hooks/use-resource-groups', () => ({
  useResourceGroups: () => mockUseResourceGroups(),
}));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string) => key,
  }),
}));

function renderField(resourceGroup = '') {
  function Harness() {
    const form = useForm({ defaultValues: { resource_group: resourceGroup } });
    return (
      <TooltipProvider>
        <FormProvider {...form}>
          <ResourceGroupFormField />
        </FormProvider>
      </TooltipProvider>
    );
  }
  return render(<Harness />);
}

describe('ResourceGroupFormField', () => {
  it('hides the field when the deployment has no resource groups', () => {
    mockUseResourceGroups.mockReturnValue({ groups: [], loading: false });
    renderField();
    expect(
      screen.queryByText('knowledgeConfiguration.resourceGroup'),
    ).not.toBeInTheDocument();
  });

  it('shows the field when a resource group is configured', () => {
    mockUseResourceGroups.mockReturnValue({
      groups: [
        { name: 'local', storage_engine: 'fs', has_elasticsearch: false },
      ],
      loading: false,
    });
    renderField();
    expect(
      screen.getByText('knowledgeConfiguration.resourceGroup'),
    ).toBeInTheDocument();
  });
});
