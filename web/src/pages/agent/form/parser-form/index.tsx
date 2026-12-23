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

import { Collapse } from '@/components/collapse';
import { useSyncExternalFormErrors } from '@/components/pipeline-operator-tabs/use-sync-external-form-errors';
import { BlockButton, Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Form } from '@/components/ui/form';
import { FileType } from '@/constants/file';
import { ParserExtensionFields } from '@/ee/components/parser-extension-fields';
import { useFetchDefaultModelDictionary } from '@/hooks/use-llm-request';
import { zodResolver } from '@hookform/resolvers/zod';
import { LucideTrash2 } from 'lucide-react';
import { memo, useCallback, useMemo } from 'react';
import { useFieldArray, useForm, useFormContext } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import { initialParserValues } from '../../constant/pipeline';
import { useFormChangeCallback } from '../../hooks/use-form-change-callback';
import { useFormValues } from '../../hooks/use-form-values';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import { buildOutputList } from '../../utils/build-output-list';
import { Output } from '../components/output';
import { AudioFormFields } from './audio-form-fields';
import { EmailFormFields } from './email-form-fields';
import { HtmlFormFields } from './html-form-fields';
import { ImageFormFields } from './image-form-fields';
import { PdfFormFields } from './pdf-form-fields';
import { PptFormFields } from './ppt-form-fields';
import { FormSchema, ParserFormSchemaType } from './schema';
import { SpreadsheetFormFields } from './spreadsheet-form-fields';
import { buildInitialParserSetup, normalizeParserFormValues } from './utils';
import { VisionEnhancementFormFields } from './vision-form-fields';
import { WordFormFields } from './word-form-fields';

export { FormSchema } from './schema';
export type { ParserFormSchemaType } from './schema';

const outputList = buildOutputList(initialParserValues.outputs);

const FileFormatWidgetMap = {
  [FileType.PDF]: PdfFormFields,
  [FileType.Spreadsheet]: SpreadsheetFormFields,
  [FileType.PowerPoint]: PptFormFields,
  [FileType.Doc]: WordFormFields,
  [FileType.Docx]: WordFormFields,
  [FileType.Audio]: AudioFormFields,
  [FileType.Email]: EmailFormFields,
  [FileType.Image]: ImageFormFields,
  [FileType.Html]: HtmlFormFields,
};

type ParserItemProps = {
  name: string;
  index: number;
  canRemove: boolean;
  onRemove: (index: number) => void;
};

function ParserItem({ name, index, canRemove, onRemove }: ParserItemProps) {
  const { t } = useTranslation();
  const form = useFormContext<ParserFormSchemaType>();

  const prefix = `${name}.${index}`;
  const fileFormat = form.watch(`setups.${index}.fileFormat`);

  const Widget =
    typeof fileFormat === 'string' && fileFormat in FileFormatWidgetMap
      ? FileFormatWidgetMap[fileFormat as keyof typeof FileFormatWidgetMap]
      : null;

  const handleRemove = useCallback(() => {
    onRemove(index);
  }, [onRemove, index]);

  return (
    <>
      {/* The file format has no visible input; keep it registered so it is
          still submitted with the form. */}
      <input type="hidden" {...form.register(`setups.${index}.fileFormat`)} />
      <Collapse
        title={t(`flow.fileFormatOptions.${fileFormat}`)}
        defaultOpen
        rightContent={
          canRemove ? (
            <Button
              type="button"
              variant="delete"
              size="icon-xs"
              onClick={handleRemove}
            >
              <LucideTrash2 className="size-4" />
            </Button>
          ) : undefined
        }
      >
        {Widget && (
          <div className="space-y-5">
            <Widget prefix={prefix} />
          </div>
        )}
      </Collapse>
    </>
  );
}

type ParserFormProps = INextOperatorForm & {
  // Dataset-side embeddings (settings page, document pipeline dialog) show a
  // fixed set of file types; only the canvas parser allows add/remove.
  fixedFileFormats?: boolean;
  // Render only the global vision-enhancement fields. Used by formats whose
  // file setup has no user-configurable options.
  visionOnly?: boolean;
};

type AddFileTypeMenuItemProps = {
  fileType: FileType;
  onSelect: (fileType: FileType) => void;
};

function AddFileTypeMenuItem({ fileType, onSelect }: AddFileTypeMenuItemProps) {
  const { t } = useTranslation();
  const handleSelect = useCallback(() => {
    onSelect(fileType);
  }, [onSelect, fileType]);

  return (
    <DropdownMenuItem onSelect={handleSelect}>
      {t(`flow.fileFormatOptions.${fileType}`)}
    </DropdownMenuItem>
  );
}

const ParserForm = ({
  node,
  onValuesChange,
  hideOutputs,
  externalErrors,
  fixedFileFormats,
  visionOnly,
}: ParserFormProps) => {
  const { t } = useTranslation();
  const defaultModelDictionary = useFetchDefaultModelDictionary();
  // Show the saved values as-is: an empty llm_id means the user cleared the
  // model, and the backend falls back to the tenant default at parse time.
  // Prefilling it here would make a cleared model reappear and be written back.
  const formValues = useFormValues(initialParserValues, node);
  // Lifts any legacy per-setup vision options onto the shared top-level
  // fields; already-normalized values pass through unchanged.
  const defaultValues = useMemo(
    () => normalizeParserFormValues(formValues),
    [formValues],
  );

  const form = useForm<z.infer<typeof FormSchema>>({
    defaultValues,
    resolver: zodResolver(FormSchema),
    mode: 'onChange',
  });

  useSyncExternalFormErrors(form, externalErrors);

  const name = 'setups';
  const { fields, append, remove } = useFieldArray({
    name,
    control: form.control,
  });

  useWatchFormChange(node?.id, form);
  useFormChangeCallback(form, onValuesChange);

  const remainingFileTypes = useMemo(() => {
    const presentFileTypes = new Set(fields.map((x) => x.fileFormat));
    return initialParserValues.setups
      .map((x) => x.fileFormat)
      .filter(
        (fileType): fileType is FileType =>
          !!fileType && !presentFileTypes.has(fileType),
      );
  }, [fields]);

  const handleAddFileType = useCallback(
    (fileType: FileType) => {
      const setup = buildInitialParserSetup(fileType, defaultModelDictionary);
      if (setup) {
        append(setup);
      }
    },
    [append, defaultModelDictionary],
  );

  const canRemove = !fixedFileFormats && fields.length > 1;

  return (
    <Form {...form}>
      <form className="space-y-5 px-5 pt-4">
        <VisionEnhancementFormFields />
        {!visionOnly && (
          <>
            <ParserExtensionFields />
            {fields.map((field, index) => {
              return (
                <ParserItem
                  key={field.id}
                  name={name}
                  index={index}
                  canRemove={canRemove}
                  onRemove={remove}
                ></ParserItem>
              );
            })}
            {!fixedFileFormats && remainingFileTypes.length > 0 && (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <BlockButton type="button">
                    {t('flow.addFileType')}
                  </BlockButton>
                </DropdownMenuTrigger>
                <DropdownMenuContent>
                  {remainingFileTypes.map((fileType) => (
                    <AddFileTypeMenuItem
                      key={fileType}
                      fileType={fileType}
                      onSelect={handleAddFileType}
                    />
                  ))}
                </DropdownMenuContent>
              </DropdownMenu>
            )}
          </>
        )}
      </form>
      {!visionOnly && !hideOutputs && (
        <div className="p-5">
          <Output list={outputList}></Output>
        </div>
      )}
    </Form>
  );
};

export default memo(ParserForm);
