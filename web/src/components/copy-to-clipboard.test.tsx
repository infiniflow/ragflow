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
import copy from 'copy-to-clipboard';
import CopyToClipboard from './copy-to-clipboard';

jest.mock('copy-to-clipboard', () => jest.fn());

jest.mock('@/hooks/common-hooks', () => ({
  useTranslate: () => ({ t: (key: string) => key }),
}));

jest.mock('./ui/tooltip', () => ({
  Tooltip: ({
    children,
    open,
  }: {
    children: JSX.Element[];
    open?: boolean;
  }) => (
    <div data-testid="tooltip" data-open={String(Boolean(open))}>
      {children}
    </div>
  ),
  TooltipContent: ({ children }: { children: JSX.Element }) => (
    <div>{children}</div>
  ),
  TooltipTrigger: ({ children }: { children: JSX.Element }) => <>{children}</>,
}));

describe('CopyToClipboard', () => {
  beforeEach(() => {
    jest.mocked(copy).mockReset().mockReturnValue(false);
  });

  it('computes only the latest reply when the user clicks copy', () => {
    const first = jest.fn(() => 'partial');
    const latest = jest.fn(() => 'complete');
    const { rerender } = render(<CopyToClipboard text={first} />);
    rerender(<CopyToClipboard text={latest} />);
    expect(first).not.toHaveBeenCalled();
    expect(latest).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button'));
    expect(latest).toHaveBeenCalledTimes(1);
    expect(copy).toHaveBeenCalledWith('complete');
  });

  it('preserves a caller click handler when copying plain text', () => {
    const onClick = jest.fn();
    render(<CopyToClipboard text="plain" onClick={onClick} />);
    fireEvent.click(screen.getByRole('button'));
    expect(onClick).toHaveBeenCalledTimes(1);
    expect(copy).toHaveBeenCalledWith('plain');
  });

  it('does not show success when copying fails', () => {
    render(<CopyToClipboard text="text" avoidButtonWrapper />);

    const button = screen.getByRole('button');
    fireEvent.click(button);

    expect(
      button.querySelector('[aria-label="copied"]'),
    ).not.toBeInTheDocument();
    expect(button.querySelector('[aria-label="copy"]')).toBeInTheDocument();
    expect(screen.getByTestId('tooltip')).toHaveAttribute('data-open', 'false');
  });

  it('shows success when copying succeeds', () => {
    jest.mocked(copy).mockReturnValue(true);
    render(<CopyToClipboard text="text" avoidButtonWrapper />);

    const button = screen.getByRole('button');
    fireEvent.click(button);

    expect(button.querySelector('[aria-label="copied"]')).toBeInTheDocument();
    expect(screen.getByTestId('tooltip')).toHaveAttribute('data-open', 'true');
  });

  it('clears success when a later copy fails', () => {
    jest.mocked(copy).mockReturnValue(true);
    render(<CopyToClipboard text="text" avoidButtonWrapper />);

    const button = screen.getByRole('button');
    fireEvent.click(button);
    expect(button.querySelector('[aria-label="copied"]')).toBeInTheDocument();

    jest.mocked(copy).mockReturnValue(false);
    fireEvent.click(button);

    expect(
      button.querySelector('[aria-label="copied"]'),
    ).not.toBeInTheDocument();
    expect(button.querySelector('[aria-label="copy"]')).toBeInTheDocument();
    expect(screen.getByTestId('tooltip')).toHaveAttribute('data-open', 'false');
  });
});
