import {
  SearchSettingFormSchema,
  type SearchSettingFormData,
} from './search-setting-hooks';
import {
  normalizeSearchLanguages,
  searchLanguageUpdate,
} from './search-languages';

const ValidFormData: SearchSettingFormData = {
  name: 'Search',
  search_config: {
    kb_ids: ['dataset-id'],
    keywords_similarity_weight: 0.7,
    web_search: false,
    similarity_threshold: 0.2,
    use_kg: false,
    rerank_id: 'rerank-id',
    use_rerank: true,
    rerank_candidates_count: 100,
    summary: true,
    llm_setting: { llm_id: 'llm-id' },
    related_search: true,
    query_mindmap: true,
    doc_ids: [],
    chat_id: '',
    highlight: false,
    keyword: false,
    cross_languages: [],
  },
};

describe('Search language settings', () => {
  it.each([
    { stored: ' French ', expected: ['French'] },
    {
      stored: [' German ', null, '', 2, 'French'],
      expected: ['German', 'French'],
    },
    { stored: '  ', expected: [] },
    { stored: null, expected: [] },
  ])(
    'loads $stored into the language selector and saves a list',
    ({ stored, expected }) => {
      const languages = normalizeSearchLanguages(stored);
      expect(languages).toEqual(expected);
      const parsed = SearchSettingFormSchema.parse({
        ...ValidFormData,
        search_config: {
          ...ValidFormData.search_config,
          cross_languages: languages,
        },
      });
      expect(parsed.search_config.cross_languages).toEqual(expected);
    },
  );

  it('does not undo a language change from another tab on an unrelated save', () => {
    const stored = ' French ';
    const untouched = normalizeSearchLanguages(stored);
    const current = { cross_languages: [] };
    const patch = searchLanguageUpdate(stored, untouched);
    expect(patch).not.toHaveProperty('cross_languages');
    expect({ ...current, ...patch }).toEqual(current);
    expect(searchLanguageUpdate([], [])).toEqual({});
    expect(searchLanguageUpdate(undefined, [])).toEqual({});
  });

  it('sends an explicit clear or replacement when the selection changes', () => {
    expect(searchLanguageUpdate(['French'], [])).toEqual({
      cross_languages: [],
    });
    expect(searchLanguageUpdate('French', ['German'])).toEqual({
      cross_languages: ['German'],
    });
    expect(searchLanguageUpdate(undefined, ['German', 'French'])).toEqual({
      cross_languages: ['German', 'French'],
    });
  });

  it('keeps the selected retrieval languages in the save payload', () => {
    const search_config = {
      ...ValidFormData.search_config,
      cross_languages: ['German', 'French'],
    };
    const parsed = SearchSettingFormSchema.parse({
      ...ValidFormData,
      search_config,
    });

    expect(parsed.search_config.cross_languages).toEqual(['German', 'French']);
  });

  it('defaults to the original query when an older search has no languages', () => {
    const search_config = {
      ...ValidFormData.search_config,
      cross_languages: undefined,
    };
    const parsed = SearchSettingFormSchema.parse({
      ...ValidFormData,
      search_config,
    });

    expect(parsed.search_config.cross_languages).toEqual([]);
  });
});

const InvalidFormData: SearchSettingFormData = {
  ...ValidFormData,
  name: '',
  search_config: {
    ...ValidFormData.search_config,
    kb_ids: [],
    rerank_id: '',
    llm_setting: { llm_id: '' },
  },
};

describe('SearchSettingFormSchema', () => {
  it('accepts valid form data', () => {
    expect(SearchSettingFormSchema.safeParse(ValidFormData).success).toBe(true);
  });

  it('reports required-field messages', () => {
    const result = SearchSettingFormSchema.safeParse(InvalidFormData);

    expect(result.success).toBe(false);
    if (result.success) return;

    const messages = Object.fromEntries(
      result.error.issues.map((issue) => [issue.path.join('.'), issue.message]),
    );
    expect(messages).toMatchObject({
      name: 'Name is required',
      'search_config.kb_ids': 'At least one dataset is required',
      'search_config.rerank_id':
        'Rerank model is required when rerank is enabled',
      'search_config.llm_setting.llm_id':
        'Model is required when AI summary, related search, or query mindmap is enabled',
    });
  });
});
