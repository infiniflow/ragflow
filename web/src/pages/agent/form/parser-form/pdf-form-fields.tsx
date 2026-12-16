import { ParseDocumentType } from '@/components/layout-recognize-form-field';
import { isEmpty } from 'lodash';
import { useMemo } from 'react';
import { useWatch } from 'react-hook-form';
import {
  LanguageFormField,
  ParserMethodFormField,
  RemoveHeaderFooterFormField,
  RmdirFormField,
  TcadpFormFields,
  TwoColumnCheckFormField,
} from './common-form-fields';
import { CommonProps } from './interface';
import { DynamicPageRange } from './dynamic-page-range';
import { useSetInitialLanguage } from './use-set-initial-language';
import { buildFieldNameWithPrefix } from './utils';

/** Renders PDF parsing controls shared by canvas and dataset configuration. */
export function PdfFormFields({ prefix }: CommonProps) {
  const parseMethodName = buildFieldNameWithPrefix('parse_method', prefix);
  const parseMethod = useWatch({
    name: parseMethodName,
  });

  const languageShown = useMemo(() => {
    const method =
      typeof parseMethod === 'string' ? parseMethod.toLowerCase() : '';
    return (
      !isEmpty(parseMethod) &&
      method !== ParseDocumentType.DeepDOC.toLowerCase() &&
      method !== ParseDocumentType.PlainText.toLowerCase() &&
      method !== ParseDocumentType.TCADPParser.toLowerCase()
    );
  }, [parseMethod]);

  // Only the DeepDoc path consumes enable_multi_column, remove_toc and
  // remove_header_footer; every other PDF parse method ignores them, so the
  // switches are offered for DeepDoc alone (an unset method resolves to
  // DeepDoc). The saved values are left untouched while the controls are hidden.
  const deepDocOnlyShown = useMemo(() => {
    const method =
      typeof parseMethod === 'string' ? parseMethod.trim().toLowerCase() : '';
    return method === '' || method === ParseDocumentType.DeepDOC.toLowerCase();
  }, [parseMethod]);

  useSetInitialLanguage({ prefix, languageShown });

  return (
    <>
      {deepDocOnlyShown && (
        <>
          <TwoColumnCheckFormField prefix={prefix} />
          <RmdirFormField prefix={prefix} />
          <RemoveHeaderFooterFormField prefix={prefix} />
        </>
      )}
      <ParserMethodFormField
        prefix={prefix}
        showMineruOptions
        layoutRecognizerField={buildFieldNameWithPrefix(
          'layout_recognizer',
          prefix,
        )}
      />
      <DynamicPageRange prefix={prefix} />

      {languageShown && <LanguageFormField prefix={prefix}></LanguageFormField>}
      <TcadpFormFields prefix={prefix} />
    </>
  );
}
