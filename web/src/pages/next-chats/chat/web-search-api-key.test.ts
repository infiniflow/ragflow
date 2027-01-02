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

import { WebSearchProvider } from '@/constants/chat';
import type { PromptConfig } from '@/interfaces/database/chat';
import {
  getWebSearchApiKey,
  getWebSearchApiKeyField,
  getWebSearchProvider,
  hasWebSearchProvider,
  isWebSearchApiKeyRequired,
  missingWebSearchApiKeyField,
} from './web-search-api-key';

describe('AnySearch configuration', () => {
  const provider = WebSearchProvider.AnySearch;

  it.each([undefined, '', '   '])(
    'allows anonymous search with key %p',
    (key) => {
      const saved = JSON.parse(
        JSON.stringify({
          web_search_provider: provider,
          anysearch_api_key: key,
          tavily_api_key: 'other-provider-key',
        }),
      );

      expect(getWebSearchProvider(saved)).toBe(provider);
      expect(getWebSearchApiKeyField(provider)).toBe('anysearch_api_key');
      expect(isWebSearchApiKeyRequired(provider)).toBe(false);
      expect(missingWebSearchApiKeyField(saved)).toBeUndefined();
      expect(hasWebSearchProvider(saved)).toBe(true);
      expect(getWebSearchApiKey(saved)).toBe(
        key === undefined ? undefined : '',
      );
    },
  );

  it('reads only the saved AnySearch key and trims it', () => {
    const saved = JSON.parse(
      JSON.stringify({
        web_search_provider: provider,
        anysearch_api_key: '  anysearch-test  ',
        tavily_api_key: 'other-provider-key',
      }),
    );
    expect(getWebSearchApiKey(saved)).toBe('anysearch-test');
  });

  it('keeps a cleared provider disabled after reload despite retained keys', () => {
    const saved = JSON.parse(
      JSON.stringify({
        web_search_provider: '',
        anysearch_api_key: 'anysearch-test',
        tavily_api_key: 'other-provider-key',
      }),
    );
    expect(getWebSearchProvider(saved)).toBeUndefined();
    expect(getWebSearchApiKey(saved)).toBeUndefined();
    expect(hasWebSearchProvider(saved)).toBe(false);
  });
});

describe('getWebSearchProvider', () => {
  it('does not select a provider for a new unconfigured dialog', () => {
    expect(getWebSearchProvider({} as PromptConfig)).toBeUndefined();
  });

  it('selects Tavily for a legacy dialog with a Tavily key', () => {
    const promptConfig = {
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchProvider(promptConfig)).toBe(WebSearchProvider.Tavily);
  });
});

describe('getWebSearchApiKey', () => {
  it('uses Tavily for dialogs saved before provider selection existed', () => {
    const promptConfig = {
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBe('tvly-test');
  });

  it('uses only the selected Querit key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.Querit,
      querit_api_key: 'querit-test',
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBe('querit-test');
  });

  it('uses only the selected Search1API key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.Search1API,
      search1api_api_key: 'search1api-test',
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBe('search1api-test');
  });

  it('does not fall back to Tavily when Search1API is selected without a key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.Search1API,
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBeUndefined();
  });

  it('uses only the selected Keirolabs key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.Keirolabs,
      keirolabs_api_key: 'keirolabs-test',
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBe('keirolabs-test');
  });

  it('does not fall back to Tavily when Keirolabs is selected without a key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.Keirolabs,
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBeUndefined();
  });

  it('uses only the selected Olostep key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.Olostep,
      olostep_api_key: 'olostep-test',
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBe('olostep-test');
  });

  it('does not fall back to Tavily when Olostep is selected without a key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.Olostep,
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBeUndefined();
  });

  it('uses only the selected Perplexity key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.Perplexity,
      perplexity_api_key: 'pplx-test',
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBe('pplx-test');
  });

  it('does not fall back to Tavily when Perplexity is selected without a key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.Perplexity,
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBeUndefined();
  });

  it('uses only the selected SearchApi key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.SearchApi,
      searchapi_api_key: 'searchapi-test',
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBe('searchapi-test');
  });

  it('does not fall back to Tavily when SearchApi is selected without a key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.SearchApi,
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBeUndefined();
  });

  it('uses only the selected SpecStream key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.SpecStream,
      specstream_api_key: 'specstream-test',
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBe('specstream-test');
  });

  it('does not fall back to Tavily when SpecStream is selected without a key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.SpecStream,
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBeUndefined();
  });

  it('uses only the selected Tapline key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.Tapline,
      tapline_api_key: 'tapline-test',
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBe('tapline-test');
  });

  it('does not fall back to Tavily when Tapline is selected without a key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.Tapline,
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBeUndefined();
  });

  it('uses only the selected Serply key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.Serply,
      serply_api_key: 'serply-test',
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBe('serply-test');
  });

  it('does not fall back to Tavily when Serply is selected without a key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.Serply,
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBeUndefined();
  });

  it('does not fall back to Tavily when Querit is selected without a key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.Querit,
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBeUndefined();
  });

  it('treats a whitespace-only key as unconfigured', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.Querit,
      querit_api_key: '   ',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBe('');
  });

  it('does not fall back to Tavily for an unsupported provider', () => {
    const promptConfig = {
      web_search_provider: 'unsupported',
      tavily_api_key: 'tvly-test',
    } as unknown as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBeUndefined();
  });

  it('treats a non-string key as unconfigured', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.Querit,
      querit_api_key: 123,
    } as unknown as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBeUndefined();
  });
});

describe('hasWebSearchProvider', () => {
  it('is false for a new unconfigured dialog', () => {
    expect(hasWebSearchProvider({} as PromptConfig)).toBe(false);
  });

  it('requires a key for providers that need one', () => {
    expect(
      hasWebSearchProvider({
        web_search_provider: WebSearchProvider.Querit,
      } as PromptConfig),
    ).toBe(false);

    expect(
      hasWebSearchProvider({
        web_search_provider: WebSearchProvider.Querit,
        querit_api_key: 'querit-test',
      } as PromptConfig),
    ).toBe(true);
  });

  it('is true for keyless You.com with no key configured', () => {
    expect(
      hasWebSearchProvider({
        web_search_provider: WebSearchProvider.YouCom,
      } as PromptConfig),
    ).toBe(true);

    expect(
      hasWebSearchProvider({
        web_search_provider: WebSearchProvider.YouCom,
        youcom_api_key: '',
      } as PromptConfig),
    ).toBe(true);
  });
});

describe('You.com key selection', () => {
  it('uses only the selected You.com key', () => {
    const promptConfig = {
      web_search_provider: WebSearchProvider.YouCom,
      youcom_api_key: 'ydc-test',
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchProvider(promptConfig)).toBe(WebSearchProvider.YouCom);
    expect(getWebSearchApiKey(promptConfig)).toBe('ydc-test');
  });
});

// Automatio, Brave, Exa, Firecrawl, Linkup, Octen and Parallel all authenticate with a key
// and have no keyless path, so none of them may show up as "usable" without one.
// Exa has a free tier of 1,000 requests/month, but it is not keyless.
describe('providers that require a key', () => {
  const cases = [
    {
      provider: WebSearchProvider.Automatio,
      keyName: 'automatio_api_key',
      key: 'automatio-test',
    },
    {
      provider: WebSearchProvider.Brave,
      keyName: 'brave_api_key',
      key: 'brave-test',
    },
    {
      provider: WebSearchProvider.Exa,
      keyName: 'exa_api_key',
      key: 'exa-test',
    },
    {
      provider: WebSearchProvider.Firecrawl,
      keyName: 'firecrawl_api_key',
      key: 'firecrawl-test',
    },
    {
      provider: WebSearchProvider.Linkup,
      keyName: 'linkup_api_key',
      key: 'linkup-test',
    },
    {
      provider: WebSearchProvider.Octen,
      keyName: 'octen_api_key',
      key: 'octen-test',
    },
    {
      provider: WebSearchProvider.Parallel,
      keyName: 'parallel_api_key',
      key: 'parallel-test',
    },
  ] as const;

  it.each(cases)(
    'reads $provider from $keyName',
    ({ provider, keyName, key }) => {
      const promptConfig = {
        web_search_provider: provider,
        [keyName]: `  ${key}  `,
        tavily_api_key: 'tvly-test',
      } as unknown as PromptConfig;

      expect(getWebSearchProvider(promptConfig)).toBe(provider);
      expect(getWebSearchApiKey(promptConfig)).toBe(key);
      expect(hasWebSearchProvider(promptConfig)).toBe(true);
    },
  );

  it.each(cases)('is unusable when $provider has no key', ({ provider }) => {
    const promptConfig = {
      web_search_provider: provider,
      tavily_api_key: 'tvly-test',
    } as PromptConfig;

    expect(getWebSearchApiKey(promptConfig)).toBeUndefined();
    expect(hasWebSearchProvider(promptConfig)).toBe(false);
  });
});

// The required marker and the save-time validation both read the same two
// helpers, so the field name and the required flag have to agree for every
// provider — a mismatch would mark a field required and then validate a
// different one.
describe('provider key field mapping', () => {
  it('maps every provider to its own prompt_config key', () => {
    expect(getWebSearchApiKeyField(WebSearchProvider.Automatio)).toBe(
      'automatio_api_key',
    );
    expect(getWebSearchApiKeyField(WebSearchProvider.Brave)).toBe(
      'brave_api_key',
    );
    expect(getWebSearchApiKeyField(WebSearchProvider.Exa)).toBe('exa_api_key');
    expect(getWebSearchApiKeyField(WebSearchProvider.Firecrawl)).toBe(
      'firecrawl_api_key',
    );
    expect(getWebSearchApiKeyField(WebSearchProvider.Keirolabs)).toBe(
      'keirolabs_api_key',
    );
    expect(getWebSearchApiKeyField(WebSearchProvider.Olostep)).toBe(
      'olostep_api_key',
    );
    expect(getWebSearchApiKeyField(WebSearchProvider.Linkup)).toBe(
      'linkup_api_key',
    );
    expect(getWebSearchApiKeyField(WebSearchProvider.Octen)).toBe(
      'octen_api_key',
    );
    expect(getWebSearchApiKeyField(WebSearchProvider.Parallel)).toBe(
      'parallel_api_key',
    );
    expect(getWebSearchApiKeyField(WebSearchProvider.Perplexity)).toBe(
      'perplexity_api_key',
    );
    expect(getWebSearchApiKeyField(WebSearchProvider.Querit)).toBe(
      'querit_api_key',
    );
    expect(getWebSearchApiKeyField(WebSearchProvider.Search1API)).toBe(
      'search1api_api_key',
    );
    expect(getWebSearchApiKeyField(WebSearchProvider.SearchApi)).toBe(
      'searchapi_api_key',
    );
    expect(getWebSearchApiKeyField(WebSearchProvider.Serply)).toBe(
      'serply_api_key',
    );
    expect(getWebSearchApiKeyField(WebSearchProvider.SpecStream)).toBe(
      'specstream_api_key',
    );
    expect(getWebSearchApiKeyField(WebSearchProvider.Tapline)).toBe(
      'tapline_api_key',
    );
    expect(getWebSearchApiKeyField(WebSearchProvider.Tavily)).toBe(
      'tavily_api_key',
    );
    expect(getWebSearchApiKeyField(WebSearchProvider.YouCom)).toBe(
      'youcom_api_key',
    );
  });

  it('has no key field when no provider is selected', () => {
    expect(getWebSearchApiKeyField(undefined)).toBeUndefined();
    expect(
      getWebSearchApiKeyField('' as unknown as WebSearchProvider),
    ).toBeUndefined();
  });

  it('requires a key for every provider except the keyless ones', () => {
    expect(isWebSearchApiKeyRequired(WebSearchProvider.Brave)).toBe(true);
    expect(isWebSearchApiKeyRequired(WebSearchProvider.Exa)).toBe(true);
    expect(isWebSearchApiKeyRequired(WebSearchProvider.Tavily)).toBe(true);
    expect(isWebSearchApiKeyRequired(WebSearchProvider.YouCom)).toBe(false);
    expect(isWebSearchApiKeyRequired(undefined)).toBe(false);
  });
});

// Exa is NOT keyless despite its free tier: 1,000 requests/month comes with no
// credit card, but every request still carries a key, so a blank field must read
// as "not configured" exactly like the other keyed providers.
describe('Exa key requirement', () => {
  it('is unusable with no key configured', () => {
    expect(
      hasWebSearchProvider({
        web_search_provider: WebSearchProvider.Exa,
      } as PromptConfig),
    ).toBe(false);

    expect(
      hasWebSearchProvider({
        web_search_provider: WebSearchProvider.Exa,
        exa_api_key: '  ',
      } as PromptConfig),
    ).toBe(false);
  });
});

// Clearing the provider emits '' from SelectWithSearch (the schema accepts it), and
// undefined means the same thing. The field lookup and the required marker have to
// agree on that, or the form marks a field required while validating nothing.
describe('cleared provider value', () => {
  const cleared = '' as unknown as WebSearchProvider;

  it('is not a provider for either helper', () => {
    expect(getWebSearchApiKeyField(cleared)).toBeUndefined();
    expect(isWebSearchApiKeyRequired(cleared)).toBe(false);
  });
});

// The save-time rule. A keyed provider without a key fails SILENTLY at runtime —
// the Internet switch never appears — so the schema rejects the save; the rule
// lives in this pure helper so it can be tested without rendering the form.
describe('missingWebSearchApiKeyField', () => {
  it('names the field when a keyed provider has no key', () => {
    expect(
      missingWebSearchApiKeyField({
        web_search_provider: WebSearchProvider.Firecrawl,
      } as PromptConfig),
    ).toBe('firecrawl_api_key');
  });

  it('names the field when the key is only whitespace', () => {
    expect(
      missingWebSearchApiKeyField({
        web_search_provider: WebSearchProvider.Linkup,
        linkup_api_key: '   ',
      } as PromptConfig),
    ).toBe('linkup_api_key');
  });

  it('accepts a keyed provider once its key is set', () => {
    expect(
      missingWebSearchApiKeyField({
        web_search_provider: WebSearchProvider.Parallel,
        parallel_api_key: 'parallel-test',
      } as PromptConfig),
    ).toBeUndefined();
  });

  it('exempts the keyless provider', () => {
    expect(
      missingWebSearchApiKeyField({
        web_search_provider: WebSearchProvider.YouCom,
      } as PromptConfig),
    ).toBeUndefined();
  });

  it('accepts an unconfigured new dialog', () => {
    expect(missingWebSearchApiKeyField({} as PromptConfig)).toBeUndefined();
    expect(missingWebSearchApiKeyField(undefined)).toBeUndefined();
  });

  it('accepts a legacy dialog that only carries a Tavily key', () => {
    expect(
      missingWebSearchApiKeyField({
        tavily_api_key: 'tvly-test',
      } as PromptConfig),
    ).toBeUndefined();
  });

  it('accepts an unknown provider instead of guessing a field', () => {
    expect(
      missingWebSearchApiKeyField({
        web_search_provider: 'unsupported',
        tavily_api_key: 'tvly-test',
      } as unknown as PromptConfig),
    ).toBeUndefined();
  });
});
