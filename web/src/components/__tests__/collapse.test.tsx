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
import { Collapse } from '../collapse';

describe('Collapse', () => {
  it('mounts and unmounts content at render time when open is controlled', () => {
    const { rerender } = render(
      <Collapse title="Section" open={false}>
        <div>inner content</div>
      </Collapse>,
    );
    expect(screen.queryByText('inner content')).not.toBeInTheDocument();

    rerender(
      <Collapse title="Section" open={true}>
        <div>inner content</div>
      </Collapse>,
    );
    expect(screen.getByText('inner content')).toBeInTheDocument();

    rerender(
      <Collapse title="Section" open={false}>
        <div>inner content</div>
      </Collapse>,
    );
    expect(screen.queryByText('inner content')).not.toBeInTheDocument();
  });

  it('notifies onOpenChange when the trigger is clicked in controlled mode', () => {
    const handleOpenChange = jest.fn();
    render(
      <Collapse title="Section" open={false} onOpenChange={handleOpenChange}>
        <div>inner content</div>
      </Collapse>,
    );

    fireEvent.click(screen.getByText('Section'));

    expect(handleOpenChange).toHaveBeenCalledWith(true);
  });

  it('toggles by itself when open is not provided', () => {
    render(
      <Collapse title="Section" defaultOpen>
        <div>inner content</div>
      </Collapse>,
    );
    expect(screen.getByText('inner content')).toBeInTheDocument();

    fireEvent.click(screen.getByText('Section'));

    expect(screen.queryByText('inner content')).not.toBeInTheDocument();
  });

  it('follows a changing defaultOpen when uncontrolled', () => {
    const { rerender } = render(
      <Collapse title="Section" defaultOpen={false}>
        <div>inner content</div>
      </Collapse>,
    );
    expect(screen.queryByText('inner content')).not.toBeInTheDocument();

    rerender(
      <Collapse title="Section" defaultOpen={true}>
        <div>inner content</div>
      </Collapse>,
    );

    expect(screen.getByText('inner content')).toBeInTheDocument();
  });
});
