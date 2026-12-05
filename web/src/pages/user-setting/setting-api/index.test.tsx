import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router';
import ApiPage from './index';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock(
  '@parent/docs/references/http_api_reference.md?raw',
  () => 'OSS API documentation',
  { virtual: true },
);

jest.mock('@/components/api-service/chat-overview-modal/api-content', () => ({
  __esModule: true,
  default: ({
    source,
    footer,
  }: {
    source: string;
    footer?: React.ReactNode;
  }) => (
    <div>
      <div>API content</div>
      <div>{source}</div>
      {footer}
    </div>
  ),
}));

jest.mock('@/components/api-service/chat-api-key-modal', () => ({
  __esModule: true,
  default: () => <div>API key modal</div>,
}));

jest.mock('@/pages/user-setting/setting-model/langfuse', () => ({
  LangfuseCard: () => <div>Langfuse configuration</div>,
}));

describe('ApiPage', () => {
  it('closes to the location stored in returnTo', () => {
    render(
      <MemoryRouter
        initialEntries={[
          {
            pathname: '/user-setting/api',
            state: { returnTo: '/datasets' },
          },
        ]}
      >
        <Routes>
          <Route path="/user-setting/api" element={<ApiPage />} />
          <Route path="/datasets" element={<div>Datasets page</div>} />
        </Routes>
      </MemoryRouter>,
    );

    expect(screen.getByText('API content')).toBeInTheDocument();
    expect(screen.getByText('OSS API documentation')).toBeInTheDocument();
    expect(screen.getByText('Langfuse configuration')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'common.close' }));

    expect(screen.getByText('Datasets page')).toBeInTheDocument();
  });
});
