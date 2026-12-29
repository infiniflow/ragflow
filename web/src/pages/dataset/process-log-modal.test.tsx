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
import React from 'react';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/hooks/common-hooks', () => ({
  useTranslate: () => ({ t: (key: string) => key }),
}));

jest.mock('./ingestion-progress', () => ({
  useIngestionProgress: () => ({
    data: null,
    error: false,
    idle: false,
    loading: false,
  }),
  IngestionProgressSummary: () => {
    const ReactLib = jest.requireActual('react');
    return ReactLib.createElement('div', { 'data-testid': 'progress-summary' });
  },
}));

import ProcessLogModal from './process-log-modal';
import { TooltipProvider } from '@/components/ui/tooltip';
import { formatTime } from '@/utils/date';

const eventTs = '2026-09-18T10:20:30+08:00';
const MissingFileMessage =
  'Parser: storage.Get("source-bucket", "source-file.txt"): The specified key does not exist.';
const MissingFileHint = 'File not found in object storage.';

type LogEvent = {
  id: number;
  ts: string;
  event_type: number;
  component: string;
  phase: number;
  message: string;
};

function renderModal(events: LogEvent[] = [], details = '') {
  return render(
    React.createElement(
      TooltipProvider,
      null,
      React.createElement(ProcessLogModal, {
        visible: true,
        onCancel: jest.fn(),
        title: 'log',
        logInfo: {
          fileName: 'doc.pdf',
          details,
          events,
        },
      }),
    ),
  );
}

describe('ProcessLogModal ingestion events', () => {
  it('does not show a progress summary when the log has no run identity', () => {
    // Memory task logs (and any other consumer without dataset/run ids) must
    // not render an ingestion-only summary.
    renderModal();
    expect(screen.queryByTestId('progress-summary')).toBeNull();
  });

  it('renders each event line prefixed with its timestamp', () => {
    renderModal([
      {
        id: 1,
        ts: eventTs,
        event_type: 0,
        component: 'Parser',
        phase: 1,
        message: 'Parser Done',
      },
      {
        id: 2,
        ts: '2026-09-18T10:21:05+08:00',
        event_type: 1,
        component: '',
        phase: 0,
        message: '[WARN] LLM call failed; retrying in 2s',
      },
      {
        id: 3,
        ts: '2026-09-18T10:21:10+08:00',
        event_type: 2,
        component: 'Compiler',
        phase: 0,
        message: '[ERROR] LLM call failed after 6 attempts',
      },
    ]);

    const times = screen.getAllByTestId('ingestion-event-time');
    expect(times).toHaveLength(3);
    expect(times[0].textContent).toBe(formatTime(eventTs));
    expect(
      screen.getByText('[WARN] LLM call failed; retrying in 2s'),
    ).toHaveClass('text-state-warning');
    expect(
      screen.getByText('[ERROR] LLM call failed after 6 attempts'),
    ).toHaveClass('text-state-error');
  });

  it('omits the timestamp span when ts is absent', () => {
    renderModal([
      {
        id: 3,
        ts: '',
        event_type: 0,
        component: 'Tokenizer',
        phase: 0,
        message: 'Tokenizer Started',
      },
    ]);

    expect(
      screen.queryByTestId('ingestion-event-time'),
    ).not.toBeInTheDocument();
    expect(screen.getByText('Tokenizer Started')).toBeInTheDocument();
  });

  it('shows one missing-file hint inside either log source', () => {
    const messages = [MissingFileMessage, `Task failed: ${MissingFileMessage}`];
    const eventsView = renderModal(
      messages.map((message, index) => ({
        id: index,
        ts: eventTs,
        event_type: index === 0 ? 0 : 2,
        component: 'Parser',
        phase: 2,
        message,
      })),
    );

    const hint = screen.getByText(MissingFileHint);
    messages.forEach((message) => {
      expect(screen.getByText(message)).toBeInTheDocument();
    });
    expect(
      screen.getByText(MissingFileMessage).closest('.overflow-y-auto')
        ?.lastElementChild,
    ).toBe(hint);

    eventsView.unmount();
    const detailsView = renderModal([], MissingFileMessage);
    expect(screen.getByText(MissingFileHint).parentElement).toHaveClass(
      'overflow-y-auto',
    );

    detailsView.unmount();
    renderModal(
      [],
      'Parser: storage.Get("source-bucket", "source-file.txt"): Access Denied.',
    );
    expect(screen.queryByText(MissingFileHint)).not.toBeInTheDocument();
  });
});
