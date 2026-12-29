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

export interface ICompilationTemplateField {
  type?: string;
  description?: string;
  rule?: string;
  [key: string]: string | undefined;
}

// Extra keys the model has to emit beyond the fixed row shape. They are part of
// the section, not of a field type: the compiler renders them into the response
// skeleton, and a key that only appears in a field's `rule` is never emitted.
export interface ICompilationTemplateOutputField {
  name?: string;
  type?: string;
  required?: boolean;
  description?: string;
  shape?: string;
}

export interface ICompilationTemplateSection {
  description?: string;
  fields: ICompilationTemplateField[];
  output_fields?: ICompilationTemplateOutputField[];
}

export interface ICompilationTemplateRaptorConfig {
  prompt?: string;
  claim_prompt?: string;
  max_token?: number;
  clustering_threshold?: number;
  clustering_ratio?: number;
  rechunk?: boolean;
}

export interface ICompilationTemplateConfig {
  kind?: string;
  llm_id?: string;
  mode?: 'entity' | 'topic';
  page_scope?: 'all' | 'entities' | 'configured_entities';
  entity?: ICompilationTemplateSection;
  relation?: ICompilationTemplateSection;
  raptor?: ICompilationTemplateRaptorConfig;
  global_rules?: string;
  rechunk?: boolean;
  rechunk_rules?: string;
  [section: string]:
    | ICompilationTemplateSection
    | ICompilationTemplateRaptorConfig
    | Record<string, unknown>
    | string
    | boolean
    | undefined;
}

export interface ICompilationTemplate {
  id: string;
  name: string;
  description: string;
  kind: string;
  config: ICompilationTemplateConfig;
  create_time?: number;
  update_time?: number;
}

export interface ICompilationTemplateListResult {
  templates: ICompilationTemplate[];
  total: number;
}

export interface ICompilationTemplateBuiltin {
  id: string;
  kind: string;
  display_name: string;
  description: string;
  config: ICompilationTemplateConfig;
}

export interface ICompilationTemplateGroup {
  id: string;
  name: string;
  description?: string;
  scope?: string;
  avatar?: string;
  create_time?: number;
  update_time?: number;
  templates: ICompilationTemplate[];
}

export interface IWikiPreset {
  id: string;
  topic: string;
  instruction: string;
  example: string;
}
