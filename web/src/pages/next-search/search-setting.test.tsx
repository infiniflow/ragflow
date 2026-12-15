import { TooltipProvider } from '@/components/ui/tooltip';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { SearchSetting } from './search-setting';

const mockUpdateSearch = jest.fn();
const mockCanManageSearch = jest.fn(() => true);

beforeAll(() => {
  global.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  Element.prototype.scrollIntoView = jest.fn();
});

jest.mock('react-i18next', () => ({
  ...jest.requireActual('react-i18next'),
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('../next-searches/hooks', () => ({
  useUpdateSearch: () => ({ updateSearch: mockUpdateSearch }),
}));
jest.mock('@/ee/pages/next-searches/search-dropdown-guard', () => ({
  useCanManageSearch: () => mockCanManageSearch(),
}));
jest.mock('@/hooks/use-user-setting-request', () => ({
  useFetchTenantInfo: () => ({ data: { tenant_id: 'team' } }),
}));
jest.mock('@/hooks/use-llm-request', () => {
  const { createContext } = jest.requireActual('react');
  return {
    ModelResourceAccessUserIdContext: createContext(null),
    ModelResourceTenantIdContext: createContext(null),
    useModelValidIds: () => ({ validIds: new Set(['model']), isSettled: true }),
  };
});
jest.mock('@/hooks/use-stale-dataset-validation', () => ({
  useRevalidateStaleDatasetIds: jest.fn(),
  useStaleDatasetFormSchema: (formSchema: unknown) => ({ formSchema }),
}));
jest.mock('@/components/avatar-name-description', () => () => null);
jest.mock('@/components/knowledge-base-item', () => ({
  KnowledgeBaseFormField: () => null,
}));
jest.mock('@/components/metadata-filter', () => ({
  MetadataFilter: () => null,
  MetadataFilterSchema: {},
}));
jest.mock('@/components/similarity-slider', () => ({
  SimilaritySliderFormField: () => null,
}));
jest.mock('@/components/rerank-candidates-count-item', () => ({
  RerankCandidatesCountFormField: () => null,
  rerankCandidatesCountSchema: {},
}));
jest.mock('@/components/rerank', () => ({}));
jest.mock('@/components/model-tree-select', () => ({ ModelTypeMap: {} }));
jest.mock('@/components/llm-setting-items/next', () => ({
  LLMIdFormField: { llm_id: jest.requireActual('zod').z.string() },
  LlmSettingFieldSchema: {},
  LlmSettingEnabledSchema: {},
  LlmSettingFieldItems: ({ llmRequired }: { llmRequired: boolean }) => (
    <input aria-label="model" required={llmRequired} value="model" readOnly />
  ),
}));

function searchSettings(crossLanguages?: unknown) {
  const data = {
    id: 'app',
    name: 'Search',
    tenant_id: 'team',
    search_config: {
      kb_ids: ['kb'],
      chat_id: 'model',
      cross_languages: crossLanguages,
    },
  } as import('../next-searches/hooks').ISearchAppDetailProps;
  return (
    <TooltipProvider>
      <SearchSetting data={data} onClose={jest.fn()} />
    </TooltipProvider>
  );
}

beforeEach(() => {
  mockUpdateSearch.mockClear();
  mockCanManageSearch.mockReturnValue(true);
});

it.each([undefined, 'English'])(
  'saves an empty list for invalid or missing languages (%s)',
  async (languages) => {
    render(searchSettings(languages));
    expect(
      await screen.findByText('chat.crossLanguagePlaceholder'),
    ).toBeVisible();
    expect(screen.getByLabelText('model')).not.toBeRequired();
    fireEvent.click(screen.getByTestId('search-settings-save'));
    await waitFor(() => expect(mockUpdateSearch).toHaveBeenCalledTimes(1));
    expect(
      mockUpdateSearch.mock.calls[0][0].search_config.cross_languages,
    ).toEqual([]);
  },
);

it('applies a later reset without unlocking the read-only selector', async () => {
  mockCanManageSearch.mockReturnValue(false);
  const { rerender } = render(searchSettings());
  expect(
    await screen.findByText('chat.crossLanguagePlaceholder'),
  ).toBeVisible();
  expect(screen.getByLabelText('model')).not.toBeRequired();
  rerender(searchSettings(['English']));
  const language = await screen.findByText('language.english');
  expect(language.closest('button')).toBeDisabled();
  expect(screen.queryByTestId('search-settings-save')).not.toBeInTheDocument();
});

it('restores, edits and saves cross-language search settings', async () => {
  render(searchSettings(['English']));
  expect(await screen.findByText('language.english')).toBeVisible();
  expect(screen.getByLabelText('model')).toBeRequired();
  fireEvent.click(screen.getByText('language.english'));
  fireEvent.click(
    await screen.findByRole('option', { name: 'language.english' }),
  );
  expect(screen.getByLabelText('model')).not.toBeRequired();
  fireEvent.click(screen.getByRole('option', { name: 'language.german' }));
  expect(screen.getByLabelText('model')).toBeRequired();
  fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
  fireEvent.click(screen.getByTestId('search-settings-save'));
  await waitFor(() => expect(mockUpdateSearch).toHaveBeenCalledTimes(1));
  const { search_config } = mockUpdateSearch.mock.calls[0][0];
  expect(search_config).toMatchObject({
    chat_id: 'model',
    cross_languages: ['German'],
  });
  expect(search_config).not.toHaveProperty('chat_settingcross_languages');
});
