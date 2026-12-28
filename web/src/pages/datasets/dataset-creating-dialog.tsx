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

import { useDatasetCreatingParserConfig } from '@/ee/pages/datasets/use-dataset-creating-parser-config';
import { FolderBrowserDialog } from '@/components/folder-browser-dialog';
import { ParserTreeSelect } from '@/components/parser-tree-select';
import { Button, ButtonLoading } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form';
import { Input } from '@/components/ui/input';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { ParseType } from '@/constants/knowledge';
import { buildParserSelectValue } from '@/hooks/use-parser-options';
import { useParserSelectHandler } from '@/hooks/use-parser-select-handler';
import { pickLocalFolder, useCapabilities } from '@/hooks/use-local-source';
import { useFetchDefaultModelDictionary } from '@/hooks/use-llm-request';
import { zodResolver } from '@hookform/resolvers/zod';
import { omit } from 'lodash';
import { FolderOpen } from 'lucide-react';
import { useEffect, useState } from 'react';
import { useForm, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import { EmbeddingModelItem } from '../dataset/setting/common-item';
import { ResourceGroupFormField } from '../dataset/setting/resource-group-form-field';

const FormId = 'dataset-creating-form';

export interface CreatingDialogPayload {
  name: string;
  [key: string]: any;
}

export interface CreatingSource {
  path: string;
  recursive: boolean;
  import_mode: 'copy' | 'reference';
}

interface InputFormProps {
  onOk?: (data: CreatingDialogPayload, source?: CreatingSource) => void;
  loading?: boolean;
}

export function InputForm({ onOk, loading }: InputFormProps) {
  const { t } = useTranslation();
  const defaultModelDictionary = useFetchDefaultModelDictionary(true);
  const { capabilities } = useCapabilities();
  const localFileSource = Boolean(capabilities?.local_file_source);

  const FormSchema = z
    .object({
      name: z
        .string()
        .min(1, {
          message: t('knowledgeList.namePlaceholder'),
        })
        .trim(),
      parse_type: z.nativeEnum(ParseType).optional(),
      embedding_model: z
        .string()
        .min(1, {
          message: t('knowledgeConfiguration.embeddingModelPlaceholder'),
        })
        .trim(),
      parser_id: z.string().optional(),
      pipeline_id: z.string().optional(),
      pipeline_version_id: z.string().optional(),
      parser_config: z.record(z.string(), z.any()).optional(),
      resource_group: z.string().optional(),
      source_kind: z.enum(['standard', 'folder']).optional(),
      source_path: z.string().optional(),
    })
    .superRefine((data, ctx) => {
      // When parse_type === BuiltIn, parser_id is required
      if (data.parse_type === ParseType.BuiltIn && !data.parser_id?.trim()) {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          message: t('knowledgeList.parserRequired'),
          path: ['parser_id'],
        });
      }
      // A folder source needs a path; the shell fills it from the native
      // picker, and a typed path is accepted as a fallback.
      if (data.source_kind === 'folder' && !data.source_path?.trim()) {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          message: t('knowledgeList.folderPathRequired'),
          path: ['source_path'],
        });
      }
      // When parse_type === Pipeline, pipeline_id required
      if (data.parse_type === ParseType.Pipeline && !data.pipeline_id) {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          message: t('knowledgeList.dataFlowRequired'),
          path: ['pipeline_id'],
        });
      }
    });

  const form = useForm<z.infer<typeof FormSchema>>({
    resolver: zodResolver(FormSchema),
    defaultValues: {
      name: '',
      parse_type: ParseType.BuiltIn,
      parser_id: 'general',
      pipeline_id: '',
      pipeline_version_id: '',
      embedding_model: defaultModelDictionary?.embd_id,
      resource_group: '',
      source_kind: 'standard',
      source_path: '',
    },
  });

  const parseType = useWatch({
    control: form.control,
    name: 'parse_type',
  });
  const parserId = useWatch({
    control: form.control,
    name: 'parser_id',
  });
  const pipelineId = useWatch({
    control: form.control,
    name: 'pipeline_id',
  });
  const pipelineVersionId = useWatch({
    control: form.control,
    name: 'pipeline_version_id',
  });
  const sourceKind = useWatch({
    control: form.control,
    name: 'source_kind',
  });

  const [browserOpen, setBrowserOpen] = useState(false);

  const { parserConfig, loading: parserConfigLoading } =
    useDatasetCreatingParserConfig({
      parseType,
      parserId,
      pipelineId,
      pipelineVersionId,
    });

  const handleParserSelect = useParserSelectHandler(form);

  function onSubmit(data: z.infer<typeof FormSchema>) {
    if (parserConfigLoading) return;

    // The dataset payload never carries the source: it is not a dataset field,
    // and the create endpoint rejects unknown keys. The folder is attached by
    // the caller once the dataset exists.
    const datasetFields = omit(data, ['source_kind', 'source_path']);
    const nextData =
      parseType === ParseType.BuiltIn
        ? omit(datasetFields, ['pipeline_id', 'pipeline_version_id'])
        : omit(datasetFields, ['parser_id']);
    if (parserConfig) {
      nextData.parser_config = parserConfig;
    }
    const source: CreatingSource | undefined =
      data.source_kind === 'folder' && data.source_path
        ? { path: data.source_path, recursive: true, import_mode: 'reference' }
        : undefined;
    onOk?.(nextData, source);
  }

  // Backfill the default embedding model once the async query resolves, but
  // never overwrite a model the user has already picked.
  useEffect(() => {
    if (defaultModelDictionary?.embd_id && !form.getValues('embedding_model')) {
      form.setValue('embedding_model', defaultModelDictionary.embd_id);
    }
  }, [defaultModelDictionary, form]);

  return (
    <>
      <Form {...form}>
        <form
          onSubmit={form.handleSubmit(onSubmit, (errors) => {
            console.warn(errors);
          })}
          className="space-y-6"
          id={FormId}
        >
          <FormField
            control={form.control}
            name="name"
            render={({ field }) => (
              <FormItem className="space-y-1">
                <FormLabel required>{t('knowledgeList.name')}</FormLabel>
                <FormControl>
                  <Input
                    placeholder={t('knowledgeList.namePlaceholder')}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />

          {localFileSource && (
            <FormField
              control={form.control}
              name="source_kind"
              render={({ field }) => (
                <FormItem className="space-y-2">
                  <FormLabel>{t('knowledgeList.dataSource')}</FormLabel>
                  <FormControl>
                    <RadioGroup
                      value={field.value ?? 'standard'}
                      onValueChange={field.onChange}
                      className="grid grid-cols-2 gap-3"
                    >
                      <label className="flex cursor-pointer items-start gap-2 rounded-lg border p-3 text-sm">
                        <RadioGroupItem value="standard" className="mt-0.5" />
                        <span>
                          <b className="block font-medium">
                            {t('knowledgeList.dataSourceStandard')}
                          </b>
                          <span className="text-text-secondary">
                            {t('knowledgeList.dataSourceStandardHint')}
                          </span>
                        </span>
                      </label>
                      <label className="flex cursor-pointer items-start gap-2 rounded-lg border p-3 text-sm">
                        <RadioGroupItem value="folder" className="mt-0.5" />
                        <span>
                          <b className="block font-medium">
                            {t('knowledgeList.dataSourceFolder')}
                          </b>
                          <span className="text-text-secondary">
                            {t('knowledgeList.dataSourceFolderHint')}
                          </span>
                        </span>
                      </label>
                    </RadioGroup>
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          )}

          {localFileSource && sourceKind === 'folder' && (
            <FormField
              control={form.control}
              name="source_path"
              render={({ field }) => (
                <FormItem className="space-y-1">
                  <FormLabel required>
                    {t('knowledgeList.folderPath')}
                  </FormLabel>
                  <div className="flex gap-2">
                    <FormControl>
                      <Input
                        placeholder={t('knowledgeList.folderPathPlaceholder')}
                        {...field}
                      />
                    </FormControl>
                    <Button
                      type="button"
                      variant="outline"
                      onClick={async () => {
                        try {
                          const picked = await pickLocalFolder();
                          if (picked.path) {
                            form.setValue('source_path', picked.path, {
                              shouldValidate: true,
                            });
                            return;
                          }
                          if (picked.unavailable) {
                            // The sidecar has no desktop to draw the dialog on
                            // (a shell on a service window station, a headless
                            // host). Browse the same filesystem in the page
                            // instead of leaving the click unanswered.
                            setBrowserOpen(true);
                          }
                        } catch {
                          // A server deployment has neither a dialog nor a
                          // browser endpoint: say so.
                          form.setError('source_path', {
                            type: 'manual',
                            message: t('knowledgeList.pickFolderUnavailable'),
                          });
                        }
                      }}
                    >
                      <FolderOpen className="size-4" />
                      {t('knowledgeList.pickFolder')}
                    </Button>
                  </div>
                  <FormMessage />
                </FormItem>
              )}
            />
          )}

          <EmbeddingModelItem line={2} isEdit={false} />
          <ResourceGroupFormField horizontal={false} />
          <FormField
            control={form.control}
            name={parseType === ParseType.BuiltIn ? 'parser_id' : 'pipeline_id'}
            render={() => (
              <FormItem>
                <ParserTreeSelect
                  value={buildParserSelectValue({
                    parseType,
                    parserId,
                    pipelineId,
                    pipelineVersionId,
                  })}
                  onChange={handleParserSelect}
                />
                <FormMessage />
              </FormItem>
            )}
          />
        </form>
      </Form>
      <DialogFooter>
        <ButtonLoading
          type="submit"
          form={FormId}
          loading={loading || parserConfigLoading}
        >
          {t('common.save')}
        </ButtonLoading>
      </DialogFooter>
      {browserOpen && (
        <FolderBrowserDialog
          onClose={() => setBrowserOpen(false)}
          onSelect={(path) => {
            form.setValue('source_path', path, { shouldValidate: true });
            setBrowserOpen(false);
          }}
        />
      )}
    </>
  );
}

interface DatasetCreatingDialogProps {
  hideModal?: () => void;
  onOk?: (
    data: CreatingDialogPayload,
    source?: CreatingSource,
  ) => Promise<any> | void;
  loading?: boolean;
}

export function DatasetCreatingDialog({
  hideModal,
  onOk,
  loading,
}: DatasetCreatingDialogProps) {
  const { t } = useTranslation();

  return (
    <Dialog open onOpenChange={hideModal}>
      <DialogContent
        className="sm:max-w-[425px] focus-visible:!outline-none flex flex-col"
        onKeyDown={(e) => {
          if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
            e.preventDefault();
            const form = document.getElementById(FormId) as HTMLFormElement;
            form?.requestSubmit();
          }
        }}
      >
        <DialogHeader>
          <DialogTitle>{t('knowledgeList.createKnowledgeBase')}</DialogTitle>
        </DialogHeader>
        <DialogDescription></DialogDescription>
        <InputForm onOk={onOk} loading={loading}></InputForm>
      </DialogContent>
    </Dialog>
  );
}
