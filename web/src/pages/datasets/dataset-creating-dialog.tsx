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
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { Textarea } from '@/components/ui/textarea';
import { ParseType } from '@/constants/knowledge';
import { buildParserSelectValue } from '@/hooks/use-parser-options';
import { useParserSelectHandler } from '@/hooks/use-parser-select-handler';
import {
  pickLocalFolder,
  useCapabilities,
  useLocalFolderSourcePreview,
} from '@/hooks/use-local-source';
import { useFetchDefaultModelDictionary } from '@/hooks/use-llm-request';
import { formatFileSize } from '@/utils/common-util';
import { zodResolver } from '@hookform/resolvers/zod';
import { omit } from 'lodash';
import { FolderOpen, Loader2 } from 'lucide-react';
import { useEffect, useState } from 'react';
import { useForm, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import { EmbeddingModelItem } from '../dataset/setting/common-item';
import { ResourceGroupFormField } from '@/components/resource-group-form-field';

const FormId = 'dataset-creating-form';

export interface CreatingDialogPayload {
  name: string;
  [key: string]: any;
}

export interface CreatingSource {
  path: string;
  recursive: boolean;
  import_mode: 'copy' | 'reference';
  ignore?: string[];
}

const DefaultFolderIgnoreInput =
  'node_modules, .git, .hg, .svn, target, dist, build, .venv, venv, __pycache__, .next, .cache, .DS_Store, *.tmp, *.swp, *~';

function parseIgnoreInput(raw?: string): string[] | undefined {
  const items = (raw ?? '')
    .split(/[,\n]/)
    .map((s) => s.trim())
    .filter(Boolean);
  return items.length > 0 ? items : undefined;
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
      source_recursive: z.boolean().optional(),
      source_import_mode: z.enum(['reference', 'copy']).optional(),
      source_ignore: z.string().optional(),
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
      source_recursive: true,
      source_import_mode: 'reference',
      source_ignore: DefaultFolderIgnoreInput,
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

  const sourcePath = useWatch({
    control: form.control,
    name: 'source_path',
  });
  const sourceRecursive = useWatch({
    control: form.control,
    name: 'source_recursive',
  });
  const sourceImportMode = useWatch({
    control: form.control,
    name: 'source_import_mode',
  });
  const sourceIgnore = useWatch({
    control: form.control,
    name: 'source_ignore',
  });

  const [browserOpen, setBrowserOpen] = useState(false);

  const previewEnabled =
    localFileSource && sourceKind === 'folder' && Boolean(sourcePath?.trim());
  const { preview, previewLoading, previewError } = useLocalFolderSourcePreview(
    {
      path: sourcePath,
      enabled: previewEnabled,
      recursive: sourceRecursive,
      import_mode: sourceImportMode,
      ignoreText: sourceIgnore,
    },
  );
  const previewErrorText =
    previewError || t('knowledgeList.localSource.previewUnavailable');

  const handlePickFolder = async () => {
    try {
      const picked = await pickLocalFolder();
      if (picked.path) {
        form.setValue('source_path', picked.path, { shouldValidate: true });
        return;
      }
      if (picked.unavailable) {
        setBrowserOpen(true);
      }
    } catch {
      form.setError('source_path', {
        type: 'manual',
        message: t('knowledgeList.pickFolderUnavailable'),
      });
    }
  };

  const handleBrowserClose = () => setBrowserOpen(false);

  const handleBrowserSelect = (path: string) => {
    form.setValue('source_path', path, { shouldValidate: true });
    setBrowserOpen(false);
  };

  const handleRecursiveChange = (checked: boolean | 'indeterminate') => {
    form.setValue('source_recursive', checked === true);
  };

  const skippedSum = preview
    ? Object.values(preview.skipped_by_reason ?? {}).reduce(
        (acc, n) => acc + (Number(n) || 0),
        0,
      )
    : 0;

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
    const datasetFields = omit(data, [
      'source_kind',
      'source_path',
      'source_recursive',
      'source_import_mode',
      'source_ignore',
    ]);
    const nextData =
      parseType === ParseType.BuiltIn
        ? omit(datasetFields, ['pipeline_id', 'pipeline_version_id'])
        : omit(datasetFields, ['parser_id']);
    if (parserConfig) {
      nextData.parser_config = parserConfig;
    }
    const source: CreatingSource | undefined =
      data.source_kind === 'folder' && data.source_path
        ? {
            path: data.source_path,
            recursive: data.source_recursive ?? true,
            import_mode: data.source_import_mode ?? 'reference',
            ignore: parseIgnoreInput(data.source_ignore),
          }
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
          className="space-y-6 max-h-[70vh] overflow-y-auto pr-1"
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
            <div className="space-y-3">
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
                        className="shrink-0"
                        onClick={handlePickFolder}
                      >
                        <FolderOpen className="size-4" />
                        {t('knowledgeList.pickFolder')}
                      </Button>
                    </div>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <div className="flex flex-wrap items-center gap-x-6 gap-y-2">
                <FormField
                  control={form.control}
                  name="source_recursive"
                  render={({ field }) => (
                    <FormItem className="flex flex-row items-center gap-2 space-y-0">
                      <FormControl>
                        <Checkbox
                          checked={field.value ?? true}
                          onCheckedChange={handleRecursiveChange}
                        />
                      </FormControl>
                      <FormLabel className="!mt-0 font-normal">
                        {t('knowledgeList.localSource.recursive')}
                      </FormLabel>
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name="source_import_mode"
                  render={({ field }) => (
                    <FormItem className="flex flex-row items-center gap-2 space-y-0">
                      <span className="text-sm text-text-secondary">
                        {t('knowledgeList.localSource.importMode')}
                      </span>
                      <FormControl>
                        <RadioGroup
                          className="flex flex-row gap-3"
                          value={field.value ?? 'reference'}
                          onValueChange={field.onChange}
                        >
                          <div className="flex items-center gap-1.5">
                            <RadioGroupItem value="reference" id="import-ref" />
                            <label
                              htmlFor="import-ref"
                              className="text-sm font-normal cursor-pointer"
                            >
                              {t('knowledgeList.localSource.importReference')}
                            </label>
                          </div>
                          <div className="flex items-center gap-1.5">
                            <RadioGroupItem value="copy" id="import-copy" />
                            <label
                              htmlFor="import-copy"
                              className="text-sm font-normal cursor-pointer"
                            >
                              {t('knowledgeList.localSource.importCopy')}
                            </label>
                          </div>
                        </RadioGroup>
                      </FormControl>
                    </FormItem>
                  )}
                />
              </div>

              <FormField
                control={form.control}
                name="source_ignore"
                render={({ field }) => (
                  <FormItem className="space-y-1">
                    <FormLabel>
                      {t('knowledgeList.localSource.ignorePatterns')}
                    </FormLabel>
                    <FormControl>
                      <Textarea
                        rows={2}
                        placeholder={t(
                          'knowledgeList.localSource.ignorePlaceholder',
                        )}
                        className="resize-none text-xs"
                        {...field}
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <div className="rounded-lg border border-border-default bg-bg-card p-3 text-sm space-y-2">
                <div className="font-medium">
                  {t('knowledgeList.localSource.previewTitle')}
                </div>
                {previewLoading && (
                  <div className="flex items-center gap-2 text-text-secondary text-xs">
                    <Loader2 className="size-3.5 animate-spin shrink-0" />
                    {t('knowledgeList.localSource.previewLoading')}
                  </div>
                )}
                {!previewLoading && previewError && (
                  <div className="text-xs text-state-error break-words">
                    {previewErrorText}
                  </div>
                )}
                {!previewLoading && !previewError && preview && (
                  <>
                    <div className="text-xs text-text-primary">
                      {t('knowledgeList.localSource.previewSummary', {
                        count: preview.file_count,
                        size: formatFileSize(preview.total_bytes),
                      })}
                    </div>
                    {preview.format_breakdown?.length > 0 && (
                      <div className="flex flex-wrap gap-1.5">
                        {preview.format_breakdown.slice(0, 8).map((item) => (
                          <span
                            key={item.ext}
                            className="rounded bg-bg-component px-1.5 py-0.5 text-xs text-text-secondary"
                          >
                            {item.ext} ({item.files})
                          </span>
                        ))}
                      </div>
                    )}
                    {skippedSum > 0 && (
                      <div className="text-xs text-text-secondary break-words">
                        {t('knowledgeList.localSource.previewSkipped', {
                          count: skippedSum,
                          binary: preview.skipped_by_reason?.binary ?? 0,
                          video: preview.skipped_by_reason?.video ?? 0,
                          oversized: preview.skipped_by_reason?.oversized ?? 0,
                          cloud:
                            preview.skipped_by_reason?.cloud_placeholder ?? 0,
                        })}
                      </div>
                    )}
                    {preview.top_directories?.length > 0 && (
                      <div className="space-y-1">
                        <div className="text-xs text-text-secondary">
                          {t('knowledgeList.localSource.previewTopDirs')}
                        </div>
                        {preview.top_directories.slice(0, 3).map((dir) => (
                          <div
                            key={dir.path}
                            className="flex min-w-0 items-center justify-between gap-3 text-xs"
                          >
                            <span
                              className="min-w-0 truncate text-text-primary"
                              title={dir.path}
                            >
                              {dir.path}
                            </span>
                            <span className="shrink-0 text-text-secondary">
                              {formatFileSize(dir.bytes)}
                            </span>
                          </div>
                        ))}
                      </div>
                    )}
                    {preview.warnings?.map((warning, idx) => (
                      <div
                        key={idx}
                        className="text-xs text-state-warning break-words"
                      >
                        {warning}
                      </div>
                    ))}
                  </>
                )}
              </div>
            </div>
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
          onClose={handleBrowserClose}
          onSelect={handleBrowserSelect}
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
        className="sm:max-w-[600px] focus-visible:!outline-none flex flex-col"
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
