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

import { SharedFrom } from '@/constants/chat';
import { TooltipProvider } from '@/components/ui/tooltip';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';

jest.mock('@/locales/config', () => ({ language: 'en' }));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/routes', () => ({
  Routes: {
    ChatWidget: '/chat/widget',
    AgentShare: '/agent/share',
    ChatShare: '/chat/share',
  },
}));

jest.mock('@/components/theme-provider', () => ({
  useIsDarkTheme: () => false,
  useSyncThemeFromParams: () => {},
}));

jest.mock('react-syntax-highlighter', () => ({
  Prism: ({ children }: { children?: React.ReactNode }) => (
    <pre>{children}</pre>
  ),
}));
jest.mock('react-syntax-highlighter/dist/esm/styles/prism', () => ({
  oneDark: {},
  oneLight: {},
}));

import EmbedDialog from '..';
import FloatingChatWidget from '@/components/floating-chat-widget';
import ChatShare from '@/pages/next-chats/share';
import { BrowserRouter } from 'react-router';
import { TextDecoderStream } from 'node:stream/web';
jest.mock('@/hooks/route-hook', () => ({}));
jest.mock('@/hooks/use-user-setting-request', () => ({}));
jest.mock('@/hooks/use-chat-request', () => ({
  useFetchExternalChatInfo: () => ({ data: {} }),
}));
jest.mock('@/hooks/use-agent-request', () => ({}));
jest.mock('@/components/embed-container', () => ({
  EmbedContainer: ({ children }: React.PropsWithChildren) => children,
}));
jest.mock('@/components/message-item', () => () => null);
jest.mock('@/components/virtual-message-list', () => ({
  VirtualMessageList: () => null,
}));
jest.mock('@/components/pdf-drawer', () => () => null);
jest.mock('@/components/pdf-drawer/hooks', () => ({
  useClickDrawer: () => ({}),
}));
jest.mock('@/components/ui/audio-button', () => ({ AudioButton: () => null }));
jest.mock('@/components/floating-chat-widget-markdown', () => () => null);
jest.mock('@/pages/agent/debug-content', () => () => null);
jest.mock('@/pages/agent/form/begin-form/utils', () => ({}));
jest.mock('@/pages/agent/hooks/use-chat-logic', () => ({
  useAwaitComponentData: () => ({ buildInputList: () => [] }),
}));
jest.mock('@/pages/agent/hooks/use-send-shared-message', () => ({}));
jest.mock('@/pages/next-chats/hooks/use-message-references', () => ({
  useMessageReferences: () => new Map(),
}));
jest.mock('@/pages/next-chats/utils', () => ({}));

const renderEmbedDialog = (props: Record<string, unknown> = {}) =>
  render(
    <TooltipProvider>
      <EmbedDialog
        visible
        hideModal={jest.fn()}
        token="agent-token"
        from={SharedFrom.Agent}
        beta="beta-token"
        isAgent
        {...props}
      />
    </TooltipProvider>,
  );

beforeAll(() => {
  global.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  Element.prototype.scrollIntoView = () => {};
});

describe('embedded chat reasoning', () => {
  const decoder = globalThis.TextDecoderStream;
  afterEach(() => {
    Object.assign(globalThis, { TextDecoderStream: decoder });
    localStorage.removeItem('thinkingLevel');
    window.history.replaceState({}, '', '/');
    jest.restoreAllMocks();
  });
  it('leaves agent links unchanged', () => {
    renderEmbedDialog();
    expect(document.querySelector('pre')?.textContent).not.toContain(
      'reasoning=',
    );
  });
  it.each([
    ['fullscreen', '0', 0],
    ['fullscreen', '5', 5],
    ['fullscreen', undefined, 5],
    ['fullscreen', 'bad', 5],
    ['widget', '0', 0],
    ['widget', '5', 5],
    ['widget', undefined, 0],
    ['widget', 'bad', 0],
  ] as const)(
    '%s link with reasoning %s sends %s',
    async (embedType, level, expected) => {
      Object.assign(globalThis, { TextDecoderStream });

      const widget = embedType === 'widget';
      localStorage.setItem('thinkingLevel', level === '5' ? '5' : '0');
      const dialog = renderEmbedDialog({
        from: SharedFrom.Chat,
        isAgent: false,
        initialWidgetSettings: { embedType, muteWidget: true },
      });
      const code = document.querySelector('pre')?.textContent ?? '';
      const url = new URL(code.match(/src="([^"]+)"/)?.[1] ?? '');
      expect(url.searchParams.get('reasoning')).toBe(
        localStorage.getItem('thinkingLevel'),
      );
      dialog.unmount();
      if (level === undefined) url.searchParams.delete('reasoning');
      if (level === 'bad') url.searchParams.set('reasoning', level);
      if (widget) url.searchParams.set('mode', 'window');
      window.history.replaceState({}, '', url);
      localStorage.setItem('thinkingLevel', level === '5' ? '0' : '5');
      const request = jest.spyOn(globalThis, 'fetch').mockResolvedValue({
        status: 200,
        clone: () => ({ json: async () => ({ code: 0 }) }),
        body: {
          pipeThrough: jest.fn().mockReturnThis(),
          getReader: () => ({ read: async () => ({ done: true }) }),
        },
      } as unknown as Response);
      const page = render(
        <TooltipProvider>
          <BrowserRouter>
            {widget ? <FloatingChatWidget /> : <ChatShare />}
          </BrowserRouter>
        </TooltipProvider>,
      );
      const input = screen.getByRole('textbox');
      await waitFor(() => expect(input).toBeEnabled());
      fireEvent.change(input, { target: { value: 'Hello' } });
      if (widget) fireEvent.keyPress(input, { key: 'Enter', charCode: 13 });
      else fireEvent.click(screen.getByTestId('chat-detail-send'));
      await waitFor(() => expect(request).toHaveBeenCalledTimes(2));
      const [path, options] = request.mock.calls[1];
      expect(path).toBe('/api/v1/chatbots/agent-token/completions');
      expect(JSON.parse(String(options?.body))).toMatchObject({
        question: 'Hello',
        reasoning: expected,
      });
      page.unmount();
    },
  );
});

describe('EmbedDialog widget settings persistence', () => {
  it('saves the full dialog state including the Embed Setup fields', async () => {
    const onSaveWidgetSettings = jest.fn().mockResolvedValue(undefined);
    renderEmbedDialog({ onSaveWidgetSettings });

    fireEvent.click(screen.getByRole('radio', { name: 'chat.dark' }));
    fireEvent.click(
      screen.getByRole('button', { name: 'flow.save widget settings' }),
    );

    await waitFor(() => expect(onSaveWidgetSettings).toHaveBeenCalledTimes(1));
    expect(onSaveWidgetSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        theme: 'dark',
        embedType: 'fullscreen',
        visibleAvatar: false,
        published: false,
        locale: '',
        userId: '',
        widgetTitle: '',
        widgetAccentColor: '#2563eb',
      }),
    );
  });

  it('restores the saved theme when reopened', () => {
    renderEmbedDialog({ initialWidgetSettings: { theme: 'dark' } });

    expect(screen.getByRole('radio', { name: 'chat.dark' })).toBeChecked();
    expect(screen.getByRole('radio', { name: 'chat.light' })).not.toBeChecked();
  });
});
