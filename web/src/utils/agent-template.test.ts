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
