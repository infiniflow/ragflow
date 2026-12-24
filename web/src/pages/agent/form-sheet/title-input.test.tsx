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
import { TitleInput } from './title-input';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

// The name-change hook writes the canvas store; the read-only assertions only
// care whether an editing entry point is rendered, not what it does.
const mockHandleNameBlur = jest.fn(() => true);
jest.mock('../hooks/use-change-node-name', () => ({
  useHandleNodeNameChange: () => ({
    name: 'My Parser',
    handleNameBlur: mockHandleNameBlur,
    handleNameChange: jest.fn(),
  }),
}));

jest.mock('../hooks/use-is-mcp', () => ({
  useIsMcp: () => false,
}));

const baseNode: any = {
  id: 'Parser:1',
  data: { label: 'Parser', name: 'My Parser' },
};

describe('TitleInput', () => {
  it('renders an edit button that switches to editing mode when editable', () => {
    render(<TitleInput node={baseNode} />);

    expect(screen.getByText('My Parser')).toBeInTheDocument();
    const editButton = screen.getByRole('button');
    fireEvent.click(editButton);
    expect(screen.getByDisplayValue('My Parser')).toBeInTheDocument();
  });

  it('renders plain text without an edit button on a read-only canvas', () => {
    render(<TitleInput node={baseNode} readOnly />);

    expect(screen.getByText('My Parser')).toBeInTheDocument();
    expect(screen.queryByRole('button')).toBeNull();
    // Never enters editing mode.
    expect(screen.queryByDisplayValue('My Parser')).toBeNull();
  });
});
