import { ParseDocumentType } from '@/components/layout-recognize-form-field';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { SpreadsheetExtensionFields } from '@/ee/components/spreadsheet-extension-fields';
import { useTranslation } from 'react-i18next';
import { useResourceTenantId } from '../../context';
import { TcadpFormFields } from './common-form-fields';
import { CommonProps } from './interface';
import { buildFieldNameWithPrefix } from './utils';

export function SpreadsheetFormFields({ prefix }: CommonProps) {
  const { t } = useTranslation();
  const resourceTenantId = useResourceTenantId();
  const parserMethodOptions = [
    { label: ParseDocumentType.DeepDOC, value: ParseDocumentType.DeepDOC },
    {
      label: ParseDocumentType.TCADPParser,
      value: ParseDocumentType.TCADPParser,
    },
  ];

  return (
    <>
      <RAGFlowFormItem
        name={buildFieldNameWithPrefix('parse_method', prefix)}
        label={t('flow.parserMethod')}
        className="space-y-0"
        labelClassName="pb-2"
      >
        <SelectWithSearch options={parserMethodOptions} />
      </RAGFlowFormItem>
      <TcadpFormFields prefix={prefix} />
      <SpreadsheetExtensionFields
        prefix={prefix}
        resourceTenantId={resourceTenantId}
      />
    </>
  );
}
