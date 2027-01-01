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

import { useFetchDatasetPipelineConfiguration } from '@/hooks/use-knowledge-request';
import {
  ModelResourceAccessUserIdContext,
  ModelResourceTenantIdContext,
} from '@/hooks/use-llm-request';
import { KnowledgeBaseProvider } from '../contexts/knowledge-base-context';
import { PageFrame } from '@/components/page-frame';
import { ParserTreeSelect } from '@/components/parser-tree-select';
import { SettingsFormLayout } from '@/components/settings-form-layout';
import { useParserTreeData } from '@/components/parser-tree-select/use-parser-tree-data';
import { usePrefillLatestPipelineVersion } from '@/components/parser-tree-select/use-prefill-latest-pipeline-version';
import PipelineOperatorTabs from '@/components/pipeline-operator-tabs';
import { Button, ButtonLoading } from '@/components/ui/button';
import Divider from '@/components/ui/divider';
import {
  Form,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form';
import { ParseType } from '@/constants/knowledge';
import { buildParserSelectValue } from '@/hooks/use-parser-options';
import { useParserSelectHandler } from '@/hooks/use-parser-select-handler';
import {
  useActiveTab,
  usePipelineOperatorNodes,
  useResetParserConfigOnPipelineChange,
} from '@/hooks/use-pipeline-operator';
import { useParserConfigDefaults } from '@/ee/hooks/use-parser-config-defaults';
import { buildParserConfigFromNodes } from '@/utils/pipeline-operator';
import { zodResolver } from '@hookform/resolvers/zod';
import { isEqual } from 'lodash';
import type { DSLComponents } from '@/interfaces/database/agent';
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import { FieldErrors, useForm, useFormState, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import ChunkMethodLearnMore from './chunk-method-learn-more';
import { IS_DESKTOP_BUILD } from '@/constants/build-target';
import LinkDataSource, {
  IDataSourceNodeProps,
} from './components/link-data-source';
import { buildFormSchema, DatasetSettingFormValues } from './form-schema';
import { GeneralForm } from './general-form';
import {
  useConnectorHandlers,
  useFetchDatasetSettingOnMount,
  usePipelineDataList,
  useSaveDatasetSetting,
} from './hooks';
import { normalizeParserConfigForComparison } from './parser-config';
import { useFetchPipelineVersionList } from '@/hooks/use-pipeline-version-request';
import { useRevealSubmitErrors } from './use-reveal-submit-errors';
import { ApplyParserConfigDialog } from './apply-parser-config-dialog';
import { hasManagePermissionPermission } from '@/ee/utils/permission-util';
import { DocumentUploadPermissionConfig } from '@/ee/pages/dataset/setting/document-upload-permission-config';

export default function DatasetSetting() {
  const { data, loading } = useFetchDatasetPipelineConfiguration();

  return (
    <ModelResourceTenantIdContext.Provider value={data?.tenant_id}>
      <ModelResourceAccessUserIdContext.Provider value={data?.user_id || null}>
        <KnowledgeBaseProvider knowledgeBase={data} loading={loading}>
          <DatasetSettingForm />
        </KnowledgeBaseProvider>
      </ModelResourceAccessUserIdContext.Provider>
    </ModelResourceTenantIdContext.Provider>
  );
}

function DatasetSettingForm() {
  const { t } = useTranslation();

  const validation = useRef<{ missing: boolean; components?: DSLComponents }>({
    missing: false,
  });
  const form = useForm<DatasetSettingFormValues>({
    resolver: (...args) => {
      const { missing, components } = validation.current;
      return zodResolver(buildFormSchema(missing, components))(...args);
    },
    defaultValues: {
      parse_type: ParseType.BuiltIn,
      pipeline_id: '',
      parser_id: '',
      parser_config: {},
      name: '',
      description: '',
      avatar: null,
      permission: '',
      language: 'English',
      embedding_model: '',
      pagerank: 0,
      connectors: [],
    },
  });

  const handleParserSelect = useParserSelectHandler(form);

  const {
    knowledgeDetails,
    loading: datasetSettingLoading,
    sourceData,
  } = useFetchDatasetSettingOnMount(form);
  const [applyParserConfigOpen, setApplyParserConfigOpen] = useState(false);
  // What the form held before the save that opens the apply dialog. It has to be
  // taken then, not when the dialog renders: resetting the form moves the
  // operator nodes onto the saved values, and a diff computed against those
  // compares every parameter with itself and reports nothing.
  const [applyParserConfigDefaults, setApplyParserConfigDefaults] =
    useState<Record<string, any>>();
  const canManageSettings = hasManagePermissionPermission(
    knowledgeDetails?.operator_permission ?? 0,
  );
  const readOnly = !canManageSettings;

  const [sourceDataState, setSourceDataState] =
    useState<IDataSourceNodeProps[]>();

  useEffect(() => {
    setSourceDataState(sourceData);
  }, [sourceData]);

  const parseType = useWatch({
    control: form.control,
    name: 'parse_type',
    defaultValue: ParseType.BuiltIn,
  });
  const pipelineId = useWatch({
    control: form.control,
    name: 'pipeline_id',
    defaultValue: '',
  });
  const pipelineVersionId = useWatch({
    control: form.control,
    name: 'pipeline_version_id',
    defaultValue: '',
  });

  const builtinPipelineId = useWatch({
    control: form.control,
    name: 'parser_id',
    defaultValue: '',
  });

  const parserSelectValue = buildParserSelectValue({
    parseType,
    parserId: builtinPipelineId,
    pipelineId,
    pipelineVersionId,
  });

  // The merged parser tree owns the option data; reusing its existence
  // verdict (same React Query cache, no extra fetches) flags a saved parser
  // or pinned pipeline version that has since been deleted.
  const { selectedLeafExists, loading: parserOptionsLoading } =
    useParserTreeData({ value: parserSelectValue });
  const pipelineParserConfig = knowledgeDetails?.parser_config as
    | Record<string, any>
    | undefined;

  const isPipelineMode = parseType === ParseType.Pipeline;
  const selectedPipelineId = isPipelineMode ? pipelineId : builtinPipelineId;
  // The saved parser_config only belongs to the pipeline (and parse type) it
  // was saved with — expose its id only while that exact pipeline is selected,
  // so that after switching, defaults come purely from the new pipeline's DSL.
  const savedParseType = knowledgeDetails?.pipeline_id
    ? ParseType.Pipeline
    : ParseType.BuiltIn;
  const savedPipelineId =
    parseType === savedParseType
      ? isPipelineMode
        ? knowledgeDetails?.pipeline_id
        : knowledgeDetails?.parser_id
      : undefined;
  const savedVersionId = isPipelineMode
    ? (knowledgeDetails?.pipeline_version_id ?? '')
    : '';

  // Reuse the select's catalog cache to prefill the latest saved version for
  // unpinned datasets.
  const { data: canvasVersions, loading: versionsLoading } =
    useFetchPipelineVersionList(
      parseType === ParseType.Pipeline && pipelineId ? pipelineId : undefined,
    );
  const latestVersionId = canvasVersions?.[0]?.id;
  // Show the outdated bang only while the form still holds the SAVED pin:
  // once the user picks a different (unsaved) version the bang would be
  // misleading (design D3: hint only, never auto-upgrade).
  const savedVersionOutdated =
    !!knowledgeDetails?.pipeline_version_outdated &&
    (pipelineVersionId ?? '') === (knowledgeDetails?.pipeline_version_id ?? '');

  // Design section 8 (T37): an unpinned dataset still pre-selects the latest
  // concrete canvas version once the version list resolves.
  usePrefillLatestPipelineVersion(
    form,
    knowledgeDetails?.pipeline_version_id,
    latestVersionId,
  );

  // The saved parser_config overrides the DSL defaults only while the
  // selection matches the saved pipeline+version binding; a different version
  // renders that version's own DSL defaults. (The form's parser_config stays
  // the display source of truth via operatorValues either way.)
  const isSavedBindingSelected =
    !!selectedPipelineId &&
    selectedPipelineId === savedPipelineId &&
    (!isPipelineMode ||
      (pipelineVersionId ?? '') === (savedVersionId || latestVersionId || ''));

  const {
    operatorNodes,
    loading: operatorNodesLoading,
    components,
    definitionUnavailable,
  } = usePipelineOperatorNodes({
    pipelineId: selectedPipelineId,
    versionId: isPipelineMode ? pipelineVersionId : undefined,
    savedParserConfig: isSavedBindingSelected
      ? pipelineParserConfig
      : undefined,
    isBuiltin: !isPipelineMode,
    versionPending: versionsLoading || (!!latestVersionId && !savedVersionId),
  });

  const { handleSave, loading: saveLoading } =
    useSaveDatasetSetting(components);

  const parserOptionMissing =
    definitionUnavailable ||
    (!!parserSelectValue && !parserOptionsLoading && !selectedLeafExists);

  useLayoutEffect(() => {
    validation.current = { missing: parserOptionMissing, components };
  }, [parserOptionMissing, components]);

  // A persisted value never fires onChange validation, so once the parser
  // options have loaded, revalidate explicitly — the saved parser or pinned
  // version may have been deleted, and the error should be visible before
  // submit. Re-running on selection changes clears the error as soon as a
  // valid option is picked. parserOptionMissing is a dep too: the verdict can
  // flip without a loading/selection transition (e.g. version data arriving
  // for an already-idle tree), and the RHF error is sticky until revalidated.
  // (Same pattern as ModelTreeSelectFormField.)
  const trigger = form.trigger;
  const parserFieldName =
    parseType === ParseType.Pipeline ? 'pipeline_id' : 'parser_id';
  useEffect(() => {
    if (
      parserOptionsLoading ||
      operatorNodesLoading ||
      (!parserSelectValue && !parserOptionMissing)
    )
      return;
    trigger(parserFieldName);
  }, [
    trigger,
    operatorNodesLoading,
    parserOptionsLoading,
    parserSelectValue,
    parserFieldName,
    parserOptionMissing,
  ]);

  useResetParserConfigOnPipelineChange({
    form,
    pipelineId: selectedPipelineId,
    versionId: isPipelineMode ? pipelineVersionId : undefined,
    savedPipelineId,
    savedVersionId: isPipelineMode ? savedVersionId : undefined,
    savedParserConfig: isSavedBindingSelected
      ? pipelineParserConfig
      : undefined,
    components,
    operatorNodes,
  });

  const { activeTab, setActiveTab } = useActiveTab(operatorNodes);

  // The tabs' starting values, in the shape the server stores. The enterprise
  // seam supplies them for the version diff it writes; the open-source build
  // gets undefined and the save carries no defaults at all.
  const panelDefaults = useParserConfigDefaults(operatorNodes, components);

  const { scrollContainerRef, handleInvalidSubmit } =
    useRevealSubmitErrors(setActiveTab);

  const handleSubmit = useCallback(
    async (data: DatasetSettingFormValues) => {
      if (readOnly) return;
      const savedValues = form.formState.defaultValues;
      const operatorDefaults = buildParserConfigFromNodes(operatorNodes);
      const [savedParserConfig, parserConfig] = [
        savedValues?.parser_config,
        form.getValues('parser_config'),
      ].map((config) =>
        normalizeParserConfigForComparison(
          config,
          operatorDefaults,
          t,
          components,
        ),
      );
      const parserSettingsChanged =
        data.parse_type !== savedValues?.parse_type ||
        (data.parser_id || '') !== (savedValues?.parser_id || '') ||
        (data.pipeline_id || '') !== (savedValues?.pipeline_id || '') ||
        (data.pipeline_version_id || '') !==
          (savedValues?.pipeline_version_id ||
            (isPipelineMode && latestVersionId) ||
            '') ||
        !isEqual(parserConfig, savedParserConfig);

      // The tabs' starting values travel with the save: the version diff is
      // computed on the server while it is written, so a parameter the form
      // filled in is not read back as one the user chose.
      const result = await handleSave(data, panelDefaults);
      if (result.code === 0) {
        form.reset(data);
        if (knowledgeDetails.document_count > 0 && parserSettingsChanged) {
          setApplyParserConfigDefaults(panelDefaults);
          setApplyParserConfigOpen(true);
        }
      }
    },
    [
      form,
      isPipelineMode,
      latestVersionId,
      handleSave,
      knowledgeDetails.document_count,
      operatorNodes,
      panelDefaults,
      components,
      readOnly,
      t,
    ],
  );

  const { errors } = useFormState({
    control: form.control,
    name: 'parser_config',
  });

  const { handleLinkOrEditSubmit, unbindFunc, handleAutoParse } =
    useConnectorHandlers(form, sourceDataState, setSourceDataState);

  const handleOperatorValuesChange = useCallback(
    (operatorId: string, values: any) => {
      const currentParserConfig = form.getValues('parser_config') || {};
      // Skip no-op syncs (e.g. a remounted tab pushing back the values it was
      // just initialized with) — otherwise each setValue re-renders the tabs,
      // which re-fires the operator form's change callback in a loop.
      if (isEqual(currentParserConfig[operatorId], values)) {
        return;
      }
      form.setValue('parser_config', {
        ...currentParserConfig,
        [operatorId]: values,
      });
    },
    [form],
  );

  const parserConfigValues = useWatch({
    control: form.control,
    name: 'parser_config',
  });

  const pipelineDataList = usePipelineDataList(sourceDataState);

  const showOperatorTabs =
    operatorNodes.length > 0 &&
    ((parseType === ParseType.Pipeline && !!pipelineId) ||
      (parseType === ParseType.BuiltIn && !!builtinPipelineId));

  const handleReset = useCallback(() => {
    form.reset();
  }, [form]);

  const settingsActions = !readOnly ? (
    <>
      <Button type="reset" variant="transparent" onClick={handleReset}>
        {t('knowledgeConfiguration.cancel')}
      </Button>

      <ButtonLoading
        type="submit"
        disabled={parserOptionMissing}
        loading={
          datasetSettingLoading ||
          saveLoading ||
          form.formState.isSubmitting ||
          (operatorNodesLoading && operatorNodes.length === 0)
        }
      >
        {t('knowledgeConfiguration.save')}
      </ButtonLoading>
    </>
  ) : undefined;

  return (
    <>
      <ApplyParserConfigDialog
        datasetId={knowledgeDetails.id}
        parserConfigDefaults={applyParserConfigDefaults}
        open={applyParserConfigOpen}
        onOpenChange={setApplyParserConfigOpen}
      />
      <PageFrame>
        <Form {...form}>
          <form
            onSubmit={form.handleSubmit(handleSubmit, handleInvalidSubmit)}
            className="flex min-h-0 flex-1 flex-col"
          >
            <SettingsFormLayout
              scrollContainerRef={scrollContainerRef}
              actions={settingsActions}
            >
              <fieldset className="m-0 w-full min-w-0 space-y-5 border-0 p-0 text-text-secondary">
                <fieldset
                  disabled={readOnly}
                  className="m-0 w-full min-w-0 space-y-5 border-0 p-0"
                >
                  <div className="text-base font-medium text-text-primary">
                    {t('knowledgeConfiguration.baseInfo')}
                  </div>
                  <GeneralForm></GeneralForm>

                  <DocumentUploadPermissionConfig
                    datasetId={knowledgeDetails?.id}
                    datasetName={knowledgeDetails?.name}
                    datasetAvatar={knowledgeDetails?.avatar}
                    tenantId={knowledgeDetails?.tenant_id}
                    readOnly={readOnly}
                  />

                  {!IS_DESKTOP_BUILD && (
                    <>
                      <Divider />
                      <LinkDataSource
                        data={pipelineDataList}
                        handleLinkOrEditSubmit={handleLinkOrEditSubmit}
                        unbindFunc={unbindFunc}
                        handleAutoParse={handleAutoParse}
                      />
                    </>
                  )}
                </fieldset>

                <Divider />
                <div className="flex items-center justify-between gap-4">
                  <div className="text-base font-medium text-text-primary">
                    {t('knowledgeConfiguration.parsingMode')}
                  </div>
                  {parseType === ParseType.BuiltIn && builtinPipelineId && (
                    <ChunkMethodLearnMore parserId={builtinPipelineId} />
                  )}
                </div>
                <FormItem className="items-center space-y-0">
                  <div className="flex items-center gap-1">
                    <FormLabel className="text-sm text-text-secondary whitespace-wrap w-1/4">
                      {t('knowledgeConfiguration.parsingMode')}
                    </FormLabel>
                    <div className="text-text-secondary w-3/4">
                      <FormField
                        control={form.control}
                        name={
                          parseType === ParseType.BuiltIn
                            ? 'parser_id'
                            : 'pipeline_id'
                        }
                        render={({ fieldState }) => (
                          <FormItem className="space-y-1">
                            <ParserTreeSelect
                              value={parserSelectValue}
                              onChange={handleParserSelect}
                              outdated={savedVersionOutdated}
                              invalid={fieldState.invalid}
                              disabled={readOnly}
                              accessUserId={knowledgeDetails?.user_id}
                            />
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                    </div>
                  </div>
                </FormItem>
                {showOperatorTabs && (
                  <PipelineOperatorTabs
                    key={parserSelectValue}
                    nodes={operatorNodes}
                    activeTab={activeTab}
                    onTabChange={setActiveTab}
                    onOperatorValuesChange={handleOperatorValuesChange}
                    operatorValues={parserConfigValues}
                    operatorFormErrors={
                      errors.parser_config as
                        | Record<string, FieldErrors | undefined>
                        | undefined
                    }
                    fixedFileFormats
                    readOnly={readOnly}
                  />
                )}
              </fieldset>
            </SettingsFormLayout>
          </form>
        </Form>
      </PageFrame>
    </>
  );
}
