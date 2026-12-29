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

import { isEqual } from 'lodash';

import {
  ICompilationTemplate,
  ICompilationTemplateBuiltin,
  ICompilationTemplateConfig,
  ICompilationTemplateGroup,
  ICompilationTemplateRaptorConfig,
  ICompilationTemplateSection,
} from '@/interfaces/database/compilation-template';
import {
  ICompilationTemplateConfigRequest,
  IUpdateCompilationTemplateGroupRequestBody,
} from '@/interfaces/request/compilation-template';

import { CompilationTemplateKind } from '@/constants/compilation';

import { FormSchemaType, TemplateSchemaType } from './schema';
import {
  DefaultTemplateValues,
  FieldKeyOrders,
  SectionPriority,
} from './constant';

export const getFieldKeyOrder = (keys: string[]): string[] => {
  const sortedKeys = [...keys].sort();
  return (
    FieldKeyOrders.find((order) => isEqual([...order].sort(), sortedKeys)) ??
    keys
  );
};

export const isConfigMetaKey = (key: string) =>
  [
    'kind',
    'llm_id',
    'global_rules',
    'example',
    'instruction',
    'synthesis',
    'use_blueprint',
    'mode',
    'rechunk',
    'rechunk_rules',
  ].includes(key);

/**
 * Config keys the section editor does not model: `guideline` carries the
 * extraction instructions (target / rules_for_entities / rules_for_relations)
 * for the structure variants, and `base_uri` is the ontology's IRI prefix.
 *
 * They are carried through the form verbatim. Anything not listed here is read
 * as a section and rewritten as `{description: '', fields: []}` — which silently
 * drops the value from the stored template on the next save.
 */
export const ConfigPassthroughKeys: string[] = ['guideline', 'base_uri'];

export const isConfigPassthroughKey = (key: string) =>
  ConfigPassthroughKeys.includes(key);

export const createEmptyField = (keys: string[]) =>
  Object.fromEntries(keys.map((key) => [key, '']));

// Section keys the editor does not render (output_fields today) have to survive
// the round trip: they are what makes the model emit the extra keys, and saving
// a group must not silently strip them.
export const normalizeSection = (
  section?: ICompilationTemplateSection,
): ICompilationTemplateSection => {
  // Unknown keys of the SECTION itself travel through. A section is not only
  // `{description, fields}`: the builtin ontology template also declares
  // `entity.output_fields`, and rebuilding the section from the two modelled
  // keys would drop it — the editor would then save a template without it.
  const { description, fields, ...rest } = (section ??
    {}) as ICompilationTemplateSection & Record<string, unknown>;
  return {
    ...rest,
    description: description ?? '',
    fields: (fields ?? []).map((field) =>
      Object.fromEntries(
        Object.entries(field).map(([key, value]) => [key, value ?? '']),
      ),
    ),
  } as ICompilationTemplateSection;
};

export const buildConfigFromBuiltin = (
  builtinTemplate: ICompilationTemplateBuiltin,
  kind: string,
): TemplateSchemaType['config'] => {
  const instruction =
    typeof builtinTemplate.config?.instruction === 'string'
      ? builtinTemplate.config.instruction
      : '';
  const example =
    typeof builtinTemplate.config?.example === 'string'
      ? builtinTemplate.config.example
      : '';
  const sections: TemplateSchemaType['config'] = {
    kind,
    global_rules:
      typeof builtinTemplate.config?.global_rules === 'string'
        ? builtinTemplate.config.global_rules
        : '',
    example:
      typeof builtinTemplate.config?.example === 'string'
        ? builtinTemplate.config.example
        : '',
    ...(typeof builtinTemplate.config?.synthesis === 'object' &&
    builtinTemplate.config?.synthesis !== null
      ? {
          synthesis: builtinTemplate.config
            .synthesis as TemplateSchemaType['config']['synthesis'],
        }
      : {}),
    use_blueprint:
      kind === CompilationTemplateKind.Artifacts &&
      (instruction.length > 0 || example.length > 0),
    mode:
      typeof builtinTemplate.config?.mode === 'string'
        ? builtinTemplate.config.mode
        : '',
    ...(kind !== CompilationTemplateKind.Tree
      ? {
          rechunk: builtinTemplate.config?.rechunk === true,
          rechunk_rules:
            typeof builtinTemplate.config?.rechunk_rules === 'string'
              ? builtinTemplate.config.rechunk_rules
              : '',
        }
      : {}),
  };

  if (
    kind === CompilationTemplateKind.Artifacts &&
    (instruction.length > 0 || example.length > 0)
  ) {
    sections.instruction = instruction;
    sections.example = example;
  }

  if (kind === CompilationTemplateKind.Tree) {
    const builtinRaptor: ICompilationTemplateRaptorConfig =
      builtinTemplate.config?.raptor ?? {};
    return {
      ...sections,
      raptor: {
        prompt: builtinRaptor.prompt ?? '',
        claim_prompt: builtinRaptor.claim_prompt ?? '',
        max_token: builtinRaptor.max_token ?? 512,
        clustering_threshold: builtinRaptor.clustering_threshold ?? 0.3,
        clustering_ratio: builtinRaptor.clustering_ratio ?? 0.5,
        rechunk: builtinRaptor.rechunk ?? false,
      },
    };
  }

  Object.entries(builtinTemplate.config ?? {}).forEach(([key, value]) => {
    if (isConfigMetaKey(key)) return;
    if (isConfigPassthroughKey(key)) {
      sections[key] = value as TemplateSchemaType['config'][string];
      return;
    }
    sections[key] = normalizeSection(
      value as ICompilationTemplateSection,
    ) as TemplateSchemaType['config'][string];
  });

  return sections;
};

export const buildFormFromLockedTemplate = (
  builtinTemplate: ICompilationTemplateBuiltin,
): FormSchemaType => ({
  name: builtinTemplate.display_name,
  description: builtinTemplate.description,
  avatar: '',
  templates: [
    {
      ...DefaultTemplateValues,
      name: builtinTemplate.display_name,
      description: builtinTemplate.description,
      kind: builtinTemplate.kind,
      config: buildConfigFromBuiltin(builtinTemplate, builtinTemplate.kind),
    },
  ],
});

export const transformDetailToForm = (
  detail: ICompilationTemplate,
): TemplateSchemaType => {
  const config = detail.config ?? {};
  const storedInstruction =
    typeof config.instruction === 'string' ? config.instruction : '';
  const storedExample =
    typeof config.example === 'string' ? config.example : '';
  const hasBlueprintContent = Boolean(
    storedInstruction.trim() || storedExample.trim(),
  );
  const base: TemplateSchemaType['config'] = {
    kind: config.kind ?? '',
    global_rules: config.global_rules ?? '',
    example: storedExample,
    ...(typeof config.synthesis === 'object' && config.synthesis !== null
      ? {
          synthesis:
            config.synthesis as TemplateSchemaType['config']['synthesis'],
        }
      : {}),
    use_blueprint:
      detail.kind === CompilationTemplateKind.Artifacts && hasBlueprintContent,
    mode: typeof config.mode === 'string' ? config.mode : '',
    ...(detail.kind !== CompilationTemplateKind.Tree
      ? {
          rechunk: config.rechunk === true,
          rechunk_rules:
            typeof config.rechunk_rules === 'string'
              ? config.rechunk_rules
              : '',
        }
      : {}),
  };

  if (
    detail.kind === CompilationTemplateKind.Artifacts &&
    hasBlueprintContent
  ) {
    base.instruction = storedInstruction;
    base.example = storedExample;
  }

  if (detail.kind === CompilationTemplateKind.Tree) {
    const raptor: ICompilationTemplateRaptorConfig = config.raptor ?? {};
    return {
      id: detail.id,
      name: detail.name ?? '',
      description: detail.description ?? '',
      kind: detail.kind ?? '',
      config: {
        ...base,
        raptor: {
          prompt: raptor.prompt ?? '',
          claim_prompt: raptor.claim_prompt ?? '',
          max_token: raptor.max_token ?? 512,
          clustering_threshold: raptor.clustering_threshold ?? 0.3,
          clustering_ratio: raptor.clustering_ratio ?? 0.5,
          rechunk: raptor.rechunk ?? false,
        },
      },
    };
  }

  Object.entries(config).forEach(([key, value]) => {
    if (isConfigMetaKey(key)) return;
    if (isConfigPassthroughKey(key)) {
      base[key] = value as TemplateSchemaType['config'][string];
      return;
    }
    base[key] = normalizeSection(
      value as ICompilationTemplateSection,
    ) as TemplateSchemaType['config'][string];
  });

  return {
    id: detail.id,
    name: detail.name ?? '',
    description: detail.description ?? '',
    kind: detail.kind ?? '',
    config: base,
  };
};

export const transformGroupDetailToForm = (
  detail: ICompilationTemplateGroup,
): FormSchemaType => {
  const templates = (detail.templates ?? []).map((template) =>
    transformDetailToForm(template),
  );

  return {
    name: detail.name ?? '',
    description: detail.description ?? '',
    avatar: detail.avatar ?? '',
    templates: templates.length > 0 ? templates : [DefaultTemplateValues],
  };
};

export const transformTemplateToPayload = (template: TemplateSchemaType) => {
  const config: ICompilationTemplateConfigRequest = {
    kind: template.kind,
  };

  Object.entries(template.config).forEach(([key, value]) => {
    if (key === 'kind') return;
    if (key === 'example' || key === 'instruction') return;
    if (key === 'synthesis') {
      config[key] = value as ICompilationTemplateConfigRequest[string];
      return;
    }
    if (isConfigPassthroughKey(key)) {
      config[key] = value as ICompilationTemplateConfigRequest[string];
      return;
    }
    if (key === 'mode') {
      config.mode = value as ICompilationTemplateConfigRequest['mode'];
      return;
    }
    if (isConfigMetaKey(key)) {
      if (typeof value === 'string' || typeof value === 'boolean')
        config[key] = value;
    } else {
      config[key] = value as ICompilationTemplateConfigRequest[string];
    }
  });

  if (template.kind === CompilationTemplateKind.Artifacts) {
    if (template.config.use_blueprint) {
      const instruction = String(template.config.instruction ?? '').trim();
      const example = String(template.config.example ?? '').trim();
      config.instruction = instruction;
      config.example = example;
    } else {
      config.instruction = '';
      config.example = '';
    }
  }

  return {
    id: template.id,
    name: template.name,
    description: template.description,
    kind: template.kind,
    config,
  };
};

/**
 * The body of a group update where exactly one template's config changes.
 *
 * Every child carries its own `name`: the group endpoint validates each entry as
 * a complete template (name, kind, config), so a payload of `{id, kind, config}`
 * is refused with "invalid template name" (102) before anything is written —
 * which is what a page that only patches the config runs into.
 */
export const buildGroupUpdatePayload = (
  templates: ICompilationTemplate[],
  templateId: string,
  fix: (config: ICompilationTemplateConfig) => ICompilationTemplateConfig,
): IUpdateCompilationTemplateGroupRequestBody => ({
  templates: templates.map((item) => ({
    id: item.id,
    name: item.name,
    description: item.description,
    kind: item.kind,
    config:
      item.id === templateId
        ? (fix(item.config) as unknown as ICompilationTemplateConfigRequest)
        : (item.config as unknown as ICompilationTemplateConfigRequest),
  })),
});

export const transformFormToPayload = (values: FormSchemaType) => {
  const template = values.templates[0];
  return {
    name: template?.name ?? values.name ?? '',
    description: template?.description ?? values.description,
    avatar: values.avatar || undefined,
    templates: values.templates.map((template) =>
      transformTemplateToPayload(template),
    ),
  };
};

export const sortSectionNames = (names: string[]): string[] => {
  const priority = SectionPriority.filter((name) => names.includes(name));
  const rest = names.filter((name) => !SectionPriority.includes(name));
  return [...priority, ...rest];
};

export const getTypeOptionsFromBuiltinSection = (
  builtinSection?: ICompilationTemplateSection,
) => {
  const typeSet = new Set<string>();
  builtinSection?.fields?.forEach((field) => {
    if (field.type) typeSet.add(field.type);
  });
  return Array.from(typeSet)
    .sort()
    .map((value) => ({ label: value, value }));
};

export const getRequiredFieldKeys = (fieldKeys: string[]) =>
  fieldKeys.includes('type') ? ['type', 'description'] : fieldKeys;

export const getAvailableTypeOptions = (
  builtinSection: ICompilationTemplateSection | undefined,
  existingFields: Record<string, string>[] | undefined,
  editingType?: string,
) => {
  const usedTypes = new Set(
    (existingFields ?? []).map((field) => field.type).filter(Boolean),
  );
  if (editingType) usedTypes.delete(editingType);
  return getTypeOptionsFromBuiltinSection(builtinSection).filter(
    (option) => !usedTypes.has(option.value),
  );
};

export const unusedTemplateName = (label: string, names: string[]) => {
  if (!names.includes(label)) {
    return label;
  }
  let suffix = 2;
  while (names.includes(`${label}(${suffix})`)) {
    suffix += 1;
  }
  return `${label}(${suffix})`;
};

export const isUntouchedBlankTemplate = (template?: {
  name?: string;
  kind?: string;
}) => !template?.name?.trim() && !template?.kind;

// A wiki template stays alone in the group, and a kind already used cannot be
// added again. Blank templates do not count as a used kind.
export const nextAvailableTemplateKind = (
  templates: { kind?: string }[],
  kindOptions: { label: string; value: string }[],
) => {
  const usedKinds = new Set(
    templates.map((item) => item.kind).filter((kind) => Boolean(kind)),
  );
  if (usedKinds.has(CompilationTemplateKind.Artifacts)) {
    return undefined;
  }
  const hasOtherKind = templates.some(
    (item) => item.kind && item.kind !== CompilationTemplateKind.Artifacts,
  );
  return kindOptions.find((option) => {
    if (usedKinds.has(option.value)) {
      return false;
    }
    if (hasOtherKind && option.value === CompilationTemplateKind.Artifacts) {
      return false;
    }
    return true;
  });
};
