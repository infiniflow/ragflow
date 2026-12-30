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

import { extraExtractorIssue } from '@/ee/utils/extractor-params-private';
import { isValidInvokeUrl } from '../../form/invoke-form/schema';
import { FormSchema as ParserFormSchema } from '../../form/parser-form/schema';
import { FormSchema as VariableAssignerFormSchema } from '../../form/variable-assigner-form/schema';
import { FormSchema as ExeSQLFormSchema } from '../../form/exesql-form/use-submit-form';
import { isEmptyMessageContent } from '../../utils';
import { CanvasIssue, CanvasIssueType, IssueTarget } from './types';

type Form = Record<string, any> | undefined;

const missingRequired = (
  target: IssueTarget,
  messageKey: string,
  blocksRun = false,
): CanvasIssue => ({
  ...target,
  type: CanvasIssueType.MissingRequired,
  messageKey,
  ...(blocksRun ? { blocksRun } : {}),
});

export function collectMessageRequiredIssues(
  form: Form,
  target: IssueTarget,
): CanvasIssue[] {
  return isEmptyMessageContent(
    form && 'text' in form ? form.text : form?.content,
  )
    ? [missingRequired(target, 'flow.messageMsg', true)]
    : [];
}

export function collectUserFillUpIssues(
  form: Form,
  target: IssueTarget,
): CanvasIssue[] {
  const incomplete = Object.values(form?.inputs ?? {}).some(
    (input: any) =>
      Array.isArray(input?.options) &&
      input.options.some(
        (option: unknown) => typeof option === 'string' && !option.trim(),
      ),
  );
  return incomplete
    ? [missingRequired(target, 'flow.inputOptionsIncomplete', true)]
    : [];
}

const isBlankRowValue = (value: unknown) =>
  value == null || (typeof value === 'string' && !value.trim());

const DataOperationRequiredFields: Record<string, string[]> = {
  updates: ['key', 'value'],
  rename_keys: ['old_key', 'new_key'],
  filter_values: ['key', 'operator', 'value'],
};

export function collectDataOperationsIssues(
  form: Form,
  target: IssueTarget,
): CanvasIssue[] {
  const incompleteKeys = ['select_keys', 'remove_keys'].some(
    (field) =>
      Array.isArray(form?.[field]) &&
      form[field].some((row: any) =>
        isBlankRowValue(typeof row === 'string' ? row : row?.name),
      ),
  );
  const incompleteRows = Object.entries(DataOperationRequiredFields).some(
    ([field, required]) =>
      Array.isArray(form?.[field]) &&
      form[field].some((row: any) =>
        required.some((key) => isBlankRowValue(row?.[key])),
      ),
  );
  return incompleteKeys || incompleteRows
    ? [missingRequired(target, 'flow.dataOperationsEntriesIncomplete', true)]
    : [];
}

export function collectInvokeIssues(
  form: Form,
  target: IssueTarget,
): CanvasIssue[] {
  const issues: CanvasIssue[] = [];

  // The Go component rejects a blank or unparseable URL before any request
  // is sent, so the canvas must catch it before Run/Publish.
  const url = typeof form?.url === 'string' ? form.url.trim() : '';
  if (!url || !isValidInvokeUrl(url)) {
    issues.push(
      missingRequired(
        target,
        url ? 'flow.invokeUrlInvalid' : 'flow.invokeUrlMissing',
        true,
      ),
    );
  }

  if (Array.isArray(form?.variables)) {
    const nonblank = (value: unknown) =>
      typeof value === 'string' && value.trim().length > 0;
    if (
      form.variables.some(
        (row: any) =>
          !nonblank(row?.key) ||
          (!nonblank(row?.ref) &&
            (row?.value == null ||
              (typeof row.value === 'string' && !nonblank(row.value)))),
      )
    ) {
      issues.push(
        missingRequired(target, 'flow.invokeVariablesIncomplete', true),
      );
    }
  }

  return issues;
}

export function collectLoopIssues(
  form: Form,
  target: IssueTarget,
): CanvasIssue[] {
  const incomplete =
    form?.loop_variables?.some(
      (row: Record<string, any>) => !row?.variable?.trim(),
    ) ||
    form?.loop_termination_condition?.some(
      (row: Record<string, any>) => {
        const operator = row?.operator?.trim();
        if (!row?.variable?.trim() || !operator) {
          return true;
        }
        if (operator === 'empty' || operator === 'not empty') {
          return false;
        }
        return (
          row.value == null ||
          (typeof row.value === 'string' && !row.value.trim())
        );
      },
    );
  return incomplete
    ? [missingRequired(target, 'flow.loopRowsIncomplete', true)]
    : [];
}

export function collectIterationIssues(
  form: Form,
  target: IssueTarget,
): CanvasIssue[] {
  const incomplete = Object.entries(form?.outputs ?? {}).some(
    ([name, output]) =>
      !name.trim() ||
      typeof (output as Record<string, unknown>)?.ref !== 'string' ||
      !(output as Record<string, string>).ref.trim(),
  );
  return incomplete
    ? [missingRequired(target, 'flow.iterationOutputsIncomplete', true)]
    : [];
}

export function collectExeSQLIssues(
  form: Form,
  target: IssueTarget,
): CanvasIssue[] {
  return ExeSQLFormSchema.safeParse(form).success
    ? []
    : [missingRequired(target, 'flow.nodeFormInvalid', true)];
}

export function collectDelimiterIssues(
  form: Form,
  target: IssueTarget,
): CanvasIssue[] {
  const incomplete = ['delimiters', 'children_delimiters'].some(
    (field) =>
      Array.isArray(form?.[field]) &&
      form[field].some((entry: unknown) => {
        const value =
          entry && typeof entry === 'object' && 'value' in entry
            ? entry.value
            : entry;
        return typeof value !== 'string' || value === '';
      }),
  );
  return incomplete
    ? [missingRequired(target, 'flow.nodeFormInvalid', true)]
    : [];
}

export function collectVariableAggregatorIssues(
  form: Form,
  target: IssueTarget,
): CanvasIssue[] {
  const incomplete =
    !Array.isArray(form?.groups) ||
    form.groups.length === 0 ||
    form.groups.some(
      (group: any) =>
        typeof group?.group_name !== 'string' ||
        !group.group_name.trim() ||
        !Array.isArray(group.variables) ||
        group.variables.length === 0 ||
        group.variables.some((variable: any) => {
          const value =
            typeof variable === 'string' ? variable : variable?.value;
          return (
            typeof value !== 'string' || !value.replace(/[{}]/g, '').trim()
          );
        }),
    );
  return incomplete
    ? [missingRequired(target, 'flow.aggregationIncomplete', true)]
    : [];
}

export function collectExtractorIssues(
  form: Form,
  target: IssueTarget,
): CanvasIssue[] {
  const issues: CanvasIssue[] = [];

  // Same always-on policy as the Agent model check: a template-created
  // pipeline ships an empty llm_id and must flag on load, not only after
  // edits.
  if (!form?.llm_id) {
    issues.push(missingRequired(target, 'flow.extractorModelMissing'));
  }
  // An extraction group switched on with nothing to extract (top_n < 1)
  // — or tags without a tag file — can be saved but would fail the Go
  // canvas build / silently skip at run time, so flag it here.
  const extraIssue = extraExtractorIssue(form);
  if (extraIssue) {
    issues.push(missingRequired(target, extraIssue.messageKey, true));
  }
  if (form?.keywords?.enabled && !(Number(form?.keywords?.top_n) > 0)) {
    issues.push(missingRequired(target, 'flow.extractorKeywordsTopNMissing'));
  }
  if (form?.questions?.enabled && !(Number(form?.questions?.top_n) > 0)) {
    issues.push(missingRequired(target, 'flow.extractorQuestionsTopNMissing'));
  }
  if (form?.tags?.enabled) {
    if (!(Number(form?.tags?.top_n) > 0)) {
      issues.push(missingRequired(target, 'flow.extractorTagsTopNMissing'));
    }
    if (!form?.tags?.tag_file_id) {
      issues.push(missingRequired(target, 'flow.extractorTagFileMissing'));
    }
  }

  return issues;
}

export function collectCompilerIssues(
  form: Form,
  target: IssueTarget,
  compilationTemplateGroupIds?: Set<string>,
): CanvasIssue[] {
  // Same always-on policy as the Agent model check: an empty operator
  // must flag on load, not only after edits.
  const groupId = form?.compilation_template_group_id;
  if (!form?.compilation_template_id?.trim() && !groupId?.trim()) {
    return [
      {
        ...target,
        type: CanvasIssueType.MissingRequired,
        messageKey: 'knowledgeConfiguration.compilationTemplateRequired',
        blocksRun: true,
      },
    ];
  }
  if (
    !form?.compilation_template_id?.trim() &&
    groupId &&
    compilationTemplateGroupIds &&
    !compilationTemplateGroupIds.has(groupId)
  ) {
    return [
      {
        ...target,
        type: CanvasIssueType.InvalidVariable,
        messageKey: 'knowledgeConfiguration.compilationTemplateUnavailable',
      },
    ];
  }
  return [];
}

export function collectParserIssues(
  form: Form,
  target: IssueTarget,
  edited: boolean,
): CanvasIssue[] {
  return edited && !ParserFormSchema.safeParse(form).success
    ? [missingRequired(target, 'flow.nodeFormInvalid')]
    : [];
}

// The backend hard-fails a run on an empty variable/operator and reports
// per-item errors for an empty parameter, so an incomplete row must be
// caught before Run/Publish. Same edited-node gate as the Parser check.
export function collectVariableAssignerIssues(
  form: Form,
  target: IssueTarget,
  edited: boolean,
): CanvasIssue[] {
  return edited && !VariableAssignerFormSchema.safeParse(form).success
    ? [missingRequired(target, 'flow.nodeFormInvalid')]
    : [];
}
