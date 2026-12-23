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

import { MessageType } from '@/constants/chat';
import { fireEvent, render, screen } from '@testing-library/react';
import MessageItem from '../index';

jest.mock('../../theme-provider', () => ({
  useTheme: () => ({ theme: 'light' }),
}));
jest.mock('../../markdown-content', () => ({
  __esModule: true,
  default: ({ content }: { content: string }) => <div>{content}</div>,
}));
jest.mock('../../svg-icon', () => ({
  __esModule: true,
  default: () => null,
}));
jest.mock('../../ragflow-avatar', () => ({ RAGFlowAvatar: () => null }));
jest.mock('../../document-download-button', () => ({
  DocumentDownloadButton: () => null,
}));
jest.mock('../../next-message-item/reference-image-list', () => ({
  ReferenceImageList: () => null,
}));
jest.mock('../../next-message-item/uploaded-message-files', () => ({
  UploadedMessageFiles: () => null,
}));
jest.mock('../group-button', () => ({
  AssistantGroupButton: () => null,
  UserGroupButton: ({
    onEdit,
    editButtonRef,
  }: {
    onEdit?: () => void;
    editButtonRef?: React.RefObject<HTMLButtonElement>;
  }) =>
    onEdit ? (
      <button
        ref={editButtonRef}
        type="button"
        data-testid="user-message-edit"
        onClick={onEdit}
      >
        edit
      </button>
    ) : null,
}));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

const EmptyRef = { chunks: [], doc_aggs: [], total: 0 };

beforeAll(() => {
  global.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

describe('User message inline edit and resend', () => {
  it('edits a user message inline and resends with updated content on Enter', () => {
    const regenerateMessage = jest.fn();
    render(
      <MessageItem
        item={{
          id: 'u1',
          role: MessageType.User,
          content: '查询 LB99 号柱',
        }}
        reference={EmptyRef}
        index={1}
        regenerateMessage={regenerateMessage}
      />,
    );

    fireEvent.click(screen.getByTestId('user-message-edit'));

    const textarea = screen.getByTestId(
      'user-message-edit-textarea',
    ) as HTMLTextAreaElement;
    expect(textarea.value).toBe('查询 LB99 号柱');

    fireEvent.change(textarea, { target: { value: '  查询 LB19 号柱  ' } });

    // IME composition Enter must not submit.
    fireEvent.keyDown(textarea, { key: 'Enter', isComposing: true });
    expect(regenerateMessage).not.toHaveBeenCalled();

    // Plain Enter submits and closes editor.
    fireEvent.keyDown(textarea, { key: 'Enter' });
    expect(regenerateMessage).toHaveBeenCalledWith(
      expect.objectContaining({
        id: 'u1',
        role: MessageType.User,
        content: '查询 LB19 号柱',
      }),
    );
    expect(screen.queryByTestId('user-message-editor')).not.toBeInTheDocument();
  });

  it('cancels editing on Escape without resending and blocks empty submit', () => {
    const regenerateMessage = jest.fn();
    render(
      <MessageItem
        item={{
          id: 'u2',
          role: MessageType.User,
          content: '原问题',
        }}
        reference={EmptyRef}
        index={1}
        regenerateMessage={regenerateMessage}
      />,
    );

    const rafQueue: FrameRequestCallback[] = [];
    const rafSpy = jest
      .spyOn(window, 'requestAnimationFrame')
      .mockImplementation((cb) => {
        rafQueue.push(cb);
        return rafQueue.length;
      });
    try {
      fireEvent.click(screen.getByTestId('user-message-edit'));
      while (rafQueue.length) rafQueue.shift()?.(0);
      const textarea = screen.getByTestId('user-message-edit-textarea');

      fireEvent.change(textarea, { target: { value: '   ' } });
      expect(screen.getByTestId('user-message-edit-submit')).toBeDisabled();

      fireEvent.keyDown(textarea, { key: 'Escape' });
      while (rafQueue.length) rafQueue.shift()?.(0);
      expect(
        screen.queryByTestId('user-message-editor'),
      ).not.toBeInTheDocument();
      expect(regenerateMessage).not.toHaveBeenCalled();
      expect(document.activeElement).toBe(
        screen.getByTestId('user-message-edit'),
      );
    } finally {
      rafSpy.mockRestore();
    }
  });
});
