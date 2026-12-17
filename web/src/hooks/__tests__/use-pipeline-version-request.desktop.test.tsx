jest.mock('@/constants/build-target', () => ({
  IS_DESKTOP_BUILD: true,
}));

const mockListAgentVersions = jest.fn();
jest.mock('@/services/agent-service', () => ({
  __esModule: true,
  default: {
    listAgentVersions: (...args: unknown[]) => mockListAgentVersions(...args),
  },
}));

import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderHook } from '@testing-library/react';
import { useFetchPipelineVersionCatalog } from '../use-pipeline-version-request';

const wrapper = ({ children }: any) => (
  <QueryClientProvider client={new QueryClient()}>
    {children}
  </QueryClientProvider>
);

describe('desktop pipeline version catalog', () => {
  it('does not request /agents/versions', async () => {
    const { result } = renderHook(
      () => useFetchPipelineVersionCatalog(true, 'user-1'),
      { wrapper },
    );
    expect(mockListAgentVersions).not.toHaveBeenCalled();
    expect(result.current.data).toEqual([]);
    expect(result.current.loading).toBe(false);
  });
});
