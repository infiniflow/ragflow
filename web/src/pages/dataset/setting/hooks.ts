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

import type { DSLComponents } from '@/interfaces/database/agent';
import { ParseType } from '@/constants/knowledge';
import { showPermissionField } from '@/ee/constants/feature-flags';
import {
  useFetchDatasetPipelineConfiguration,
  useUpdateKnowledge,
} from '@/hooks/use-knowledge-request';
import { IConnector } from '@/interfaces/database/dataset';
import { useDataSourceInfo } from '@/pages/user-setting/data-source/constant';
import {
  transformOperatorConfig,
  transformSavedParserConfigToForm,
} from '@/utils/pipeline-operator';
import { pick } from 'lodash';
import {
  Dispatch,
  SetStateAction,
  useCallback,
  useEffect,
  useMemo,
} from 'react';
import { UseFormReturn } from 'react-hook-form';
import { DatasetSettingFormValues } from './form-schema';

export function useHasParsedDocument(isEdit?: boolean) {
  const { data: knowledgeDetails } = useFetchDatasetPipelineConfiguration({
    isEdit,
  });
  return knowledgeDetails.chunk_count > 0;
}

export const useFetchDatasetSettingOnMount = (
  form: UseFormReturn<DatasetSettingFormValues>,
) => {
  const { data: knowledgeDetails, loading } =
    useFetchDatasetPipelineConfiguration();
  const { dataSourceInfo } = useDataSourceInfo();

  const sourceData = useMemo(() => {
    return (knowledgeDetails?.connectors ?? []).map(
      (connector: IConnector) => ({
        ...connector,
        icon:
          dataSourceInfo[connector.source as keyof typeof dataSourceInfo]
            ?.icon || '',
      }),
    );
  }, [knowledgeDetails?.connectors, dataSourceInfo]);

  useEffect(() => {
    const formParserConfig = transformSavedParserConfigToForm(
      knowledgeDetails.parser_config as Record<string, any> | undefined,
    );

    const formValues = {
      ...pick(knowledgeDetails, [
        'description',
        'name',
        'permission',
        'language',
        'connectors',
        'pagerank',
        'avatar',
        'pipeline_id',
        'pipeline_version_id',
        'parser_id',
        'resource_group',
      ]),
      description: knowledgeDetails.description ?? '',
      embedding_model: knowledgeDetails.embedding_model,
      resource_group: knowledgeDetails.resource_group ?? '',
      connectors: sourceData,
      parse_type: knowledgeDetails.pipeline_id
        ? ParseType.Pipeline
        : ParseType.BuiltIn,
      // Backfill the pinned version (design section 5/C2); an absent pin
      // renders as the empty (track latest) form value.
      pipeline_version_id: knowledgeDetails.pipeline_version_id ?? '',
      parser_config: formParserConfig,
    } as DatasetSettingFormValues;
    form.reset(formValues);
  }, [form, knowledgeDetails, sourceData]);

  return { knowledgeDetails, loading, sourceData };
};

export const useSaveDatasetSetting = (components?: DSLComponents) => {
  const { saveKnowledgeConfiguration, loading } = useUpdateKnowledge();
  const { data: knowledgeDetails } = useFetchDatasetPipelineConfiguration();

  const handleSave = useCallback(
    async (
      values: DatasetSettingFormValues,
      // What the operator tabs started from, already in the shape the server
      // stores. The enterprise seam supplies it; the open-source build gets
      // undefined and sends nothing. The version diff is computed on save, so the
      // values travel with the request and are not stored: without them the
      // history reads a model setting the form preset as one the user chose.
      parserConfigDefaults?: Record<string, any>,
    ) => {
      const payload: Record<string, any> = { ...values };
      if (!showPermissionField) {
        delete payload.permission;
      }
      const currentGroup = String(
        knowledgeDetails?.resource_group ??
          knowledgeDetails?.storage_profile ??
          '',
      );
      if (String(payload.resource_group ?? '') === currentGroup) {
        delete payload.resource_group;
      }

      // Apply forward transforms to parser_config if in pipeline mode. Each node
      // (e.g. Extractor:AutoExtractDefault) already carries its own modular
      // metadata, so no flat top-level `metadata`/`parent_child` key is emitted
      // — the Go backend requires component-scoped keys. Skip any non-operator
      // (flat, key-without-":") entries that may linger from a stale form copy.
      if (payload.parser_config) {
        payload.parser_config = transformOperatorConfig(
          payload.parser_config,
          components,
        );
      }
      if (parserConfigDefaults) {
        payload.parser_config_defaults = parserConfigDefaults;
      }

      if (payload.parse_type === ParseType.BuiltIn) {
        payload.pipeline_id = undefined;
        // A version pin only exists for a dataflow pipeline; drop it in
        // built-in mode so no stale canvas version is submitted.
        payload.pipeline_version_id = undefined;
      } else {
        payload.parser_id = undefined;
      }
      return saveKnowledgeConfiguration(payload);
    },
    [saveKnowledgeConfiguration, components, knowledgeDetails],
  );

  return { handleSave, loading };
};

export const usePipelineDataList = (sourceData: any[] | undefined) => {
  const { dataSourceInfo } = useDataSourceInfo();

  return useMemo(
    () =>
      sourceData?.map((item) => ({
        ...item,
        icon:
          dataSourceInfo[item.source as keyof typeof dataSourceInfo]?.icon ||
          '',
      })),
    [sourceData, dataSourceInfo],
  );
};

export const useConnectorHandlers = (
  form: UseFormReturn<any>,
  sourceData?: any[],
  setSourceData?: Dispatch<SetStateAction<any[] | undefined>>,
) => {
  const { dataSourceInfo } = useDataSourceInfo();

  const handleLinkOrEditSubmit = useCallback(
    (data: any[] | undefined) => {
      if (data) {
        const connectors = data.map((connector) => ({
          ...connector,
          auto_parse: (connector as IConnector).auto_parse === '0' ? '0' : '1',
          icon:
            dataSourceInfo[connector.source as keyof typeof dataSourceInfo]
              ?.icon || '',
        }));
        setSourceData?.(connectors);
        form.setValue('connectors', connectors || []);
      }
    },
    [dataSourceInfo, form, setSourceData],
  );

  const unbindFunc = useCallback(
    (data: any) => {
      if (data) {
        const connectors = sourceData?.filter(
          (connector) => connector.id !== data.id,
        );
        setSourceData?.(connectors);
        form.setValue('connectors', connectors || []);
      }
    },
    [sourceData, form, setSourceData],
  );

  const handleAutoParse = useCallback(
    ({
      source_id,
      isAutoParse,
    }: {
      source_id: string;
      isAutoParse: boolean;
    }) => {
      if (source_id) {
        const connectors = sourceData?.map((connector) => {
          if (connector.id === source_id) {
            return {
              ...connector,
              auto_parse: isAutoParse ? '1' : '0',
            };
          }
          return connector;
        });
        setSourceData?.(connectors);
        form.setValue('connectors', connectors || []);
      }
    },
    [sourceData, form, setSourceData],
  );

  return { handleLinkOrEditSubmit, unbindFunc, handleAutoParse };
};
