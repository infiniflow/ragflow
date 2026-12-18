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

import { IFlowTemplate } from '@/interfaces/database/agent';
import { normalizeAgentTemplates } from './agent-template';

const Template = {
  id: 'template-1',
  title: { en: 'English title', zh: '中文标题', de: 'Deutscher Titel' },
  description: {
    en: 'English description',
    zh: '中文描述',
    de: 'Beschreibung',
  },
} as IFlowTemplate;

describe('normalizeAgentTemplates', () => {
  it('handles null response lists and null localized objects', () => {
    expect(normalizeAgentTemplates(null)).toEqual([]);

    const [normalized] = normalizeAgentTemplates([
      {
        ...Template,
        title: null,
        description: null,
      } as unknown as IFlowTemplate,
    ]);

    expect(normalized.title).toEqual({
      en: 'template-1',
      zh: 'template-1',
      de: 'template-1',
    });
    expect(normalized.description).toEqual({ en: '', zh: '', de: '' });
  });

  it('filters templates with empty or whitespace-only ids', () => {
    const normalized = normalizeAgentTemplates([
      { ...Template, id: '' },
      { ...Template, id: '   ' },
      Template,
    ]);

    expect(normalized).toHaveLength(1);
    expect(normalized[0].id).toBe('template-1');
  });

  it('falls back to English for missing translations without changing valid text', () => {
    const [normalized] = normalizeAgentTemplates([
      {
        ...Template,
        title: { en: 'English title', zh: null, de: null },
        description: { en: '', zh: null, de: 'Beschreibung' },
      } as unknown as IFlowTemplate,
    ]);

    expect(normalized.title).toEqual({
      en: 'English title',
      zh: 'English title',
      de: 'English title',
    });
    expect(normalized.description).toEqual({
      en: '',
      zh: '',
      de: 'Beschreibung',
    });
  });
});
