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

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

import { ResourceMetadata } from './resource-metadata';

describe('ResourceMetadata', () => {
  it('renders creation time and additional metadata with secondary text styles', () => {
    const { container } = render(
      <ResourceMetadata
        createTime="14/03/2025 14:53:39"
        items={[
          { key: 'size', content: '1.5 GB' },
          { key: 'pending', content: '2 files pending' },
          { key: 'parsing', content: '12 files parsing' },
        ]}
      />,
    );

    expect(screen.getByText(/common.createdAt/)).toHaveTextContent(
      'common.createdAt 14/03/2025 14:53:39',
    );
    expect(screen.getByText('1.5 GB')).toBeInTheDocument();
    expect(screen.getByText('2 files pending')).toBeInTheDocument();
    expect(screen.getByText('12 files parsing')).toBeInTheDocument();
    expect(container.firstChild).toHaveClass(
      'min-w-0',
      'truncate',
      'text-xs',
      'text-text-secondary',
    );
  });

  it('renders items when creation time is unavailable', () => {
    render(<ResourceMetadata items={[{ key: 'size', content: '0 bytes' }]} />);

    expect(screen.getByText('0 bytes')).toBeInTheDocument();
    expect(screen.queryByText(/common.createdAt/)).not.toBeInTheDocument();
  });

  it('renders nothing without creation time or items', () => {
    const { container } = render(<ResourceMetadata />);

    expect(container).toBeEmptyDOMElement();
  });
});
