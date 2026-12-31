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

import { fireEvent, render, screen } from '@testing-library/react';
import { PublishConfirmDialog } from './publish-confirm-dialog';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (k: string) => k }),
}));

jest.mock('@/components/ui/tooltip', () => ({
  RAGFlowTooltip: ({ children }: { children: React.ReactNode }) => children,
}));

jest.mock('../hooks/use-is-pipeline', () => ({
  useIsPipeline: () => true,
}));

jest.mock('./alias-form-dialog', () => ({
  AliasFormDialog: ({ open }: { open: boolean }) =>
    open ? <div data-testid="publish-confirm-dialog" /> : null,
}));

const agentDetail = { id: 'pipe-1', title: 'pipe' } as never;

describe('PublishConfirmDialog', () => {
  it('disables publishing with a tooltip trigger wrapper when disabled', () => {
    render(
      <PublishConfirmDialog
        agentDetail={agentDetail}
        loading={false}
        onPublish={jest.fn()}
        disabled
        disabledReason="multiple extractors"
      />,
    );
    const button = screen.getByRole('button');
    expect(button).toBeDisabled();
    fireEvent.click(button);
    expect(screen.queryByTestId('publish-confirm-dialog')).toBeNull();
  });

  it('opens the dialog when enabled', () => {
    render(
      <PublishConfirmDialog
        agentDetail={agentDetail}
        loading={false}
        onPublish={jest.fn()}
      />,
    );
    fireEvent.click(screen.getByRole('button'));
    expect(screen.getByTestId('publish-confirm-dialog')).not.toBeNull();
  });
});
