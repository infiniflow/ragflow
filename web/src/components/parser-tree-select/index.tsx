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

import { RAGFlowTooltip } from '@/components/ui/tooltip';
import {
  parseParserOptionValue,
  ParserOptionKind,
} from '@/hooks/use-parser-options';
import { cn } from '@/lib/utils';
import { AlertCircle } from 'lucide-react';
import { useCallback } from 'react';
import { useTranslation } from 'react-i18next';
import { ParserUnavailableLabel } from '../parser-unavailable-label';
import { PipelineVersionLabel } from '../pipeline-version-label';
import { TreeSelect, TreeSelectNode } from '../tree-select';
import { useParserTreeData } from './use-parser-tree-data';

export interface ParserTreeSelectProps {
  // Packed value produced by buildParserSelectValue, e.g. "builtin:general" or
  // "pipeline:<pipelineId>:<versionId>".
  value?: string;
  // Called with the resolved kind, the raw backend id and (for pipeline
  // version leaves) the version id on selection.
  onChange: (
    kind: ParserOptionKind | null,
    rawId: string,
    versionId?: string,
  ) => void;
  // Shows a non-interactive warning icon at the end of the trigger when the
  // pinned version is no longer the latest. The two callers define "outdated"
  // differently (dataset settings: only while the saved pin is still held;
  // document dialog: whenever the selection differs from latest), so the
  // component only renders what the caller computes.
  outdated?: boolean;
  // True when the owning form field failed validation (e.g. the saved parser
  // option no longer exists) — paints the trigger border like other invalid
  // form controls.
  invalid?: boolean;
  placeholder?: string;
  disabled?: boolean;
  accessUserId?: string;
}

// ParserTreeSelect is the single dropdown that merges builtin parsers and
// dataflow pipelines with their saved versions: builtin parsers are
// selectable root-level leaves, pipelines are non-selectable branches (the
// draft) whose version leaves are the only pipeline-side choices. It is a
// controlled component: the parent owns the form fields and translates the
// kind/id pair into parser_id / pipeline_id / pipeline_version_id /
// parse_type (see useParserSelectHandler).
export function ParserTreeSelect({
  value,
  onChange,
  outdated,
  invalid,
  placeholder,
  disabled,
  accessUserId,
}: ParserTreeSelectProps) {
  const { t } = useTranslation();
  const {
    treeData,
    expandedIds,
    onExpandedChange,
    onSearchChange,
    loading,
    selectedLeafExists,
  } = useParserTreeData({ value, accessUserId });

  const handleChange = useCallback(
    (id: string) => {
      const parsed = parseParserOptionValue(id);
      if (!parsed) {
        onChange(null, '');
        return;
      }
      onChange(parsed.kind, parsed.rawId, parsed.versionId);
    },
    [onChange],
  );

  // Reuse the leaf's rich label (title + secondary alias / builtin tag) for
  // the closed-select display, except for aliased versions: there the trigger
  // caps the alias at 30% of its width with an ellipsis (the dropdown row
  // keeps the full alias). While the option list is still loading the node is
  // undefined — fall back to the placeholder instead of a blank.
  const renderSelected = useCallback(
    (node: TreeSelectNode | undefined) => {
      if (!node) return placeholder ?? t('common.pleaseSelect');
      const alias = node.data?.alias;
      if (alias) {
        return (
          <PipelineVersionLabel
            title={node.data?.title ?? ''}
            alias={alias}
            className="w-full"
            aliasClassName="max-w-[30%]"
          />
        );
      }
      return node.label ?? node.title;
    },
    [placeholder, t],
  );

  // When the saved value references a parser or version that no longer exists
  // (e.g. a deleted pipeline or pruned version) and options have finished
  // loading, render a localized "unavailable" label instead of the raw
  // internal value.
  const renderMissingParser = useCallback(() => <ParserUnavailableLabel />, []);

  // The outdated icon is a pure hint. The Radix tooltip trigger renders a
  // raw <button> with no `type`, which inside the surrounding forms (dataset
  // settings, document pipeline dialog) defaults to type="submit" — clicking
  // the icon would submit the form, and stopPropagation alone cannot cancel
  // that native default action. type="button" removes it, while the click
  // handlers still swallow the event before it bubbles to the TreeSelect
  // trigger, so the click neither toggles the dropdown nor changes branch
  // expansion. It is hidden while the value is already
  // reported as missing — a deleted pin is the stronger signal.
  const stopHintClick = useCallback((e: React.SyntheticEvent) => {
    e.stopPropagation();
  }, []);

  const trailingAddon =
    outdated && (loading || selectedLeafExists) ? (
      <RAGFlowTooltip
        tooltip={t('flow.version.outdated')}
        type="button"
        onClick={stopHintClick}
        onPointerDown={stopHintClick}
      >
        <AlertCircle className="size-4 flex-shrink-0 text-state-warning" />
      </RAGFlowTooltip>
    ) : undefined;

  return (
    <TreeSelect
      data={treeData}
      value={value}
      onChange={handleChange}
      placeholder={
        placeholder ?? t('knowledgeConfiguration.parserSelectPlaceholder')
      }
      disabled={disabled}
      className={cn(invalid && 'border-destructive')}
      showSearch
      expandedIds={expandedIds}
      onExpandedChange={onExpandedChange}
      onSearchChange={onSearchChange}
      loading={loading}
      renderSelected={renderSelected}
      renderMissingValue={renderMissingParser}
      trailingAddon={trailingAddon}
    />
  );
}
