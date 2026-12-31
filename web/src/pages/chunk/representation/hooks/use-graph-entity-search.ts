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

import { type SelectWithSearchFlagOptionType } from '@/components/originui/select-with-search';
import {
  findEntityDisplayNameByKeyword,
  getEntityDisplayName,
} from '@/components/structure-graph/adapters';
import { type ClickableNode } from '@/components/structure-graph/representation-renderer';
import { CompilationTemplateKind } from '@/constants/compilation';
import { graphEditEnabled } from '@/ee/constants/feature-flags';
import { useFetchDocumentStructureGraph } from '@/hooks/use-document-request';
import { useDebounce } from 'ahooks';
import { useCallback, useMemo, useState } from 'react';
import { useSelectedTemplate } from './use-selected-template';

export function useGraphEntitySearch(
  onNodeClick?: (node: ClickableNode) => void,
) {
  const [graphKeywords, setGraphKeywords] = useState('');
  const [searchKeyword, setSearchKeyword] = useState(''); // ExpandableSearchInput value
  const [selectedNodeId, setSelectedNodeId] = useState(''); // entity name

  // Non-graph kinds search server-side with the same ?keywords= query the
  // graph-kind Enter search uses; the two inputs never show at once, and the
  // handlers below keep at most one of the two keyword sources non-empty.
  const debouncedSearchKeyword = useDebounce(searchKeyword, { wait: 500 });
  const { data, loading } = useFetchDocumentStructureGraph(
    debouncedSearchKeyword || graphKeywords,
  );
  const templates = useMemo(() => data?.templates ?? [], [data?.templates]);
  const {
    selectedTemplateId,
    setSelectedTemplateId,
    selectedTemplate,
    selectedKind,
  } = useSelectedTemplate(templates);
  const isGraphKind = selectedKind === CompilationTemplateKind.KnowledgeGraph;

  const entityOptions = useMemo<SelectWithSearchFlagOptionType[]>(
    () =>
      (selectedTemplate?.entities ?? []).map((entity) => {
        const name = getEntityDisplayName(entity);
        return {
          label: name,
          value: name,
          keywords: [name, ...(entity.aliases ?? [])],
        };
      }),
    [selectedTemplate?.entities],
  );

  // Only refill the select when the selected entity is still in the current
  // graph data, to avoid showing raw text with no matching option
  const selectedEntityName =
    selectedNodeId &&
    (selectedTemplate?.entities ?? []).some(
      (entity) => getEntityDisplayName(entity) === selectedNodeId,
    )
      ? selectedNodeId
      : '';

  // Picking an option behaves like an Enter search: refetch the server-side
  // keyword subgraph for that entity (fresh graph + entity count) and keep the
  // node highlighted, in addition to the chunk navigation.
  const handleSelectEntity = useCallback(
    (name: string) => {
      if (!name) {
        setGraphKeywords('');
        setSearchKeyword('');
        setSelectedNodeId('');
        return;
      }
      setSelectedNodeId(name);
      setGraphKeywords(name);
      setSearchKeyword('');
      const entity = (selectedTemplate?.entities ?? []).find(
        (item) => getEntityDisplayName(item) === name,
      );
      if (entity) {
        // Enterprise graph editing: an entity without chunk lineage (e.g. added
        // manually) forwards an empty list so the chunk list shows every chunk
        // instead of staying on the previous entity's filter. Community keeps
        // the original "only entities with source chunks" behavior.
        if (graphEditEnabled) {
          onNodeClick?.({
            id: entity.id ?? name,
            name,
            source_chunk_ids: entity.source_chunk_ids ?? [],
          });
        } else if (entity.source_chunk_ids?.length) {
          onNodeClick?.({
            id: entity.id ?? name,
            name,
            source_chunk_ids: entity.source_chunk_ids,
          });
        }
      }
    },
    [selectedTemplate?.entities, onNodeClick],
  );

  const handleNoMatchEnter = useCallback(
    (keywords: string) => {
      // Enter on a keyword that exactly names an entity must behave like
      // picking it from the dropdown. Only unmatched text falls back to the
      // raw keyword subgraph with no highlighted node.
      const entityName = findEntityDisplayNameByKeyword(
        selectedTemplate?.entities ?? [],
        keywords,
      );
      if (entityName) {
        handleSelectEntity(entityName);
        return;
      }
      setGraphKeywords(keywords);
      setSearchKeyword('');
      setSelectedNodeId('');
    },
    [selectedTemplate?.entities, handleSelectEntity],
  );

  const handleSearchKeywordChange = useCallback((value: string) => {
    setSearchKeyword(value);
  }, []);

  // Two-way binding: clicking a graph node selects it in the dropdown,
  // then forwards to chunk navigation like before. In the enterprise editor a
  // node with no source chunks forwards an empty chunk list, which clears the
  // chunk filter (all chunks); the community view stays inert.
  const handleNodeClick = useCallback(
    (node: ClickableNode) => {
      if (isGraphKind && node.name) {
        setSelectedNodeId(node.name);
      }
      if (graphEditEnabled) {
        onNodeClick?.({
          ...node,
          source_chunk_ids: node.source_chunk_ids ?? [],
        });
        return;
      }
      if (!node.source_chunk_ids?.length) return;
      onNodeClick?.(node);
    },
    [isGraphKind, onNodeClick],
  );

  const handleTemplateChange = useCallback(
    (templateId: string) => {
      setSelectedTemplateId(templateId);
      setGraphKeywords('');
      setSearchKeyword('');
      setSelectedNodeId('');
    },
    [setSelectedTemplateId],
  );

  return {
    data,
    loading,
    templates,
    selectedTemplateId,
    selectedTemplate,
    isGraphKind,
    entityOptions,
    searchKeyword,
    // Mirror the fetch driver (debouncedSearchKeyword || graphKeywords): the
    // two keyword inputs swap whenever the result kind flips isGraphKind, so
    // when the expandable-input channel drove the current subgraph, show its
    // keyword — not a stale graph keyword left behind by an earlier failed
    // Enter search.
    graphSelectValue:
      selectedEntityName || debouncedSearchKeyword || graphKeywords,
    highlightNodeId: selectedEntityName || null,
    handleSelectEntity,
    handleNoMatchEnter,
    handleSearchKeywordChange,
    handleTemplateChange,
    handleNodeClick,
  };
}
