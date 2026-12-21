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

import {
  MarkdownReferencePreview,
  MarkdownReferenceRenderer,
  MarkdownReferenceText,
} from '../reference-text';

jest.mock('react-markdown', () => ({ __esModule: true, default: () => null }));

it('updates a citation in place when its renderer changes', () => {
  const { rerender } = render(
    <MarkdownReferenceRenderer.Provider value={(text) => <em>{text}</em>}>
      <MarkdownReferenceText>[1]</MarkdownReferenceText>
    </MarkdownReferenceRenderer.Provider>,
  );
  const citation = screen.getByText('[1]');

  rerender(
    <MarkdownReferenceRenderer.Provider value={(text) => <em>引用 {text}</em>}>
      <MarkdownReferenceText>[1]</MarkdownReferenceText>
    </MarkdownReferenceRenderer.Provider>,
  );

  expect(screen.getByText('引用 [1]')).toBe(citation);
});

it('only renders citation preview content when its child is mounted', () => {
  const renderPreview = jest.fn(() => <span>出处</span>);
  const preview = <MarkdownReferencePreview render={renderPreview} />;
  const { rerender } = render(<div />);
  expect(renderPreview).not.toHaveBeenCalled();

  rerender(<div>{preview}</div>);
  expect(screen.getByText('出处')).toBeInTheDocument();
  expect(renderPreview).toHaveBeenCalledTimes(1);
});
