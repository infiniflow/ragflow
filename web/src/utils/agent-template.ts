import { LanguageAbbreviation } from '@/constants/common';
import { IFlowTemplate } from '@/interfaces/database/agent';

type LocalizedTemplateText = IFlowTemplate['title'];

function normalizeLocalizedText(
  text: LocalizedTemplateText | null | undefined,
  fallback: string,
): LocalizedTemplateText {
  const en = text?.en ?? fallback;
  return {
    en,
    zh: text?.zh ?? en,
    de: text?.de ?? en,
  };
}

export function resolveTemplateLanguage(
  language: string,
): keyof IFlowTemplate['title'] {
  if (language === LanguageAbbreviation.Zh) {
    return 'zh';
  }
  if (language === LanguageAbbreviation.De) {
    return 'de';
  }
  return 'en';
}

export function normalizeAgentTemplates(
  templates: IFlowTemplate[] | null | undefined,
): IFlowTemplate[] {
  return (templates ?? [])
    .filter((template) => template.id?.trim())
    .map((template) => ({
      ...template,
      title: normalizeLocalizedText(template.title, template.id),
      description: normalizeLocalizedText(template.description, ''),
    }));
}
