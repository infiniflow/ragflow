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

import EmbedDialog, { buildWidgetSnippet } from '..';

const renderAgentEmbedDialog = (props: Record<string, unknown> = {}) =>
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

describe('EmbedDialog widget settings persistence', () => {
  it('saves the full dialog state including the Embed Setup fields', async () => {
    const onSaveWidgetSettings = jest.fn().mockResolvedValue(undefined);
    renderAgentEmbedDialog({ onSaveWidgetSettings });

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
    renderAgentEmbedDialog({ initialWidgetSettings: { theme: 'dark' } });

    expect(screen.getByRole('radio', { name: 'chat.dark' })).toBeChecked();
    expect(screen.getByRole('radio', { name: 'chat.light' })).not.toBeChecked();
  });
});

describe('buildWidgetSnippet', () => {
  it('checks messages against the origin the widget iframe is served from', () => {
    const snippet = buildWidgetSnippet(
      'http://192.168.1.49:8080/chat/widget?shared_id=token',
      'http://192.168.1.49:8080',
    );

    expect(snippet).toContain(
      "if(e.origin!=='http://192.168.1.49:8080')return;",
    );
    expect(snippet).not.toContain('9222');
  });

  it('keeps IPv6 origins intact', () => {
    const snippet = buildWidgetSnippet(
      'http://[::1]:8080/chat/widget?shared_id=token',
      'http://[::1]:8080',
    );

    expect(snippet).toContain("if(e.origin!=='http://[::1]:8080')return;");
  });
});
