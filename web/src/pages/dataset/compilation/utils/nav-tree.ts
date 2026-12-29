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

import {
  adaptPageIndexToTreeData,
  adaptTreeToTreeData,
  getEntityDisplayName,
} from '@/components/structure-graph/adapters';
import { TreeDataItem } from '@/components/ui/tree-view';
import { CompilationTemplateKind } from '@/constants/compilation';
import { DatasetNavNode } from '@/interfaces/database/dataset-nav';
import {
  IStructureGraphEntity,
  IStructureGraphTemplate,
} from '@/interfaces/database/document-structure';
import trim from 'lodash/trim';

export type NavEntityClickHandler = (
  docNode: DatasetNavNode,
  name: string,
  description: string,
) => void;

type BuildNavTreeDataOptions = {
  childrenMap: Record<string, DatasetNavNode[]>;
  childrenErrorParents?: Record<string, boolean>;
  structureMap: Record<string, IStructureGraphTemplate[]>;
  /**
   * Search mode: the items are a pruned forest — the matched document leaves
   * plus the cluster path above each of them, every row carrying parent_kwd —
   * so branches come from the payload instead of a lazy /children request.
   */
  searchMode?: boolean;
  onNodeClick: (node: DatasetNavNode, parentName: string | null) => void;
  onNodeExpand: (node: DatasetNavNode) => void;
  onEntityClick?: NavEntityClickHandler;
  loadingPlaceholder: string;
  errorPlaceholder: string;
};

function getEntityDescription(entity: IStructureGraphEntity): string {
  return entity.description ?? entity.discription ?? '';
}

// Kinds without a tree-shaped relation adapter fall back to a flat list.
function buildFlatEntityItems(
  entities: IStructureGraphEntity[],
): TreeDataItem[] {
  return entities
    .map((entity) => ({
      id: entity.id ?? entity.name ?? '',
      name: getEntityDisplayName(entity),
      entityType: entity.type,
    }))
    .filter((item) => item.id);
}

function buildTemplateChildren(
  template: IStructureGraphTemplate,
): TreeDataItem[] {
  switch (template.kind) {
    case CompilationTemplateKind.PageIndex:
      return adaptPageIndexToTreeData(template);
    case CompilationTemplateKind.Tree:
    case 'raptor':
      return adaptTreeToTreeData(template);
    default:
      return buildFlatEntityItems(template.entities);
  }
}

// Adapter output uses raw entity ids; re-id under the document node's tree id
// so ids stay unique across the whole nav tree, and wire entity clicks.
function decorateStructureItems(
  items: TreeDataItem[],
  entityById: Map<string, IStructureGraphEntity>,
  idPrefix: string,
  onEntityClick?: (entity: IStructureGraphEntity) => void,
  hitNames?: ReadonlySet<string>,
): TreeDataItem[] {
  return items.map((item) => {
    const entity = entityById.get(item.id);
    return {
      ...item,
      id: `${idPrefix}/${item.id}`,
      // Only the chapter a keyword search matched is a hit; the rest of the
      // subgraph is the context that makes it readable.
      highlighted: isChapterHit(entity, item, hitNames) || undefined,
      onClick:
        entity && onEntityClick ? () => onEntityClick(entity) : undefined,
      children: item.children?.length
        ? decorateStructureItems(
            item.children,
            entityById,
            idPrefix,
            onEntityClick,
            hitNames,
          )
        : undefined,
    };
  });
}

// isChapterHit tells whether a chapter row is one the keywords matched. The
// structure graph's keyword mode marks those itself, but that mode also SCOPES
// the response to the matched subgraph, and the nav tree fetches a hit's graph
// unfiltered, so the signal is normally the search's matched names (lowercased by
// the writer, hence the comparison).
function isChapterHit(
  entity: IStructureGraphEntity | undefined,
  item: TreeDataItem,
  hitNames?: ReadonlySet<string>,
): boolean {
  if (entity?.matched === true) {
    return true;
  }
  if (!hitNames?.size) {
    return false;
  }
  return hitNames.has((entity?.name ?? item.id ?? '').toLowerCase());
}

// pruneToMatchedRows keeps each matched chapter with EVERYTHING below it, plus
// the ancestors needed to reach it. A match is the root of the evidence: its
// section is shown whole, so an unmatched subsection under it survives unmarked,
// while a row beside it (nothing matched, no match below) is dropped and a pure
// path row keeps the path alone. underHit carries that down.
//
// A kept row that ends up holding nothing loses its branch state: the tree reads
// children/hasChildren, so a stale flag would leave an empty expandable row.
function pruneToMatchedRows(
  items: TreeDataItem[],
  underHit = false,
): TreeDataItem[] {
  const kept: TreeDataItem[] = [];
  for (const item of items) {
    const hit = underHit || item.highlighted === true;
    const children = item.children?.length
      ? pruneToMatchedRows(item.children, hit)
      : [];
    if (!hit && children.length === 0) {
      continue;
    }
    kept.push(
      children.length
        ? { ...item, children, hasChildren: true }
        : { ...item, children: undefined, hasChildren: undefined },
    );
  }
  return kept;
}

// Entity items mount directly under the document node — the template itself
// is not rendered as a tree node, its id only prefixes entity ids so they
// stay unique when a document has multiple templates.
function buildStructureTreeData(
  templates: IStructureGraphTemplate[],
  idPrefix: string,
  onEntityClick?: (entity: IStructureGraphEntity) => void,
  hitNames?: ReadonlySet<string>,
): TreeDataItem[] {
  return templates.flatMap((template) => {
    const entityById = new Map<string, IStructureGraphEntity>(
      template.entities
        .map((entity) => [entity.id ?? entity.name ?? '', entity] as const)
        .filter(([id]) => !!id),
    );
    return decorateStructureItems(
      buildTemplateChildren(template),
      entityById,
      `${idPrefix}/${template.template_id}`,
      onEntityClick,
      hitNames,
    );
  });
}

// navNodeIdentity is the key every rendered row is identified by, in both browse
// and search mode: two documents may share a name, and a cluster's display name
// is the key its children reference through parent_kwd.
//
// The type comes from the API, never from how a row renders: a document with a
// chapter tree is still a document although it draws as a branch, so icons and
// indents cannot stand in for `type`.
function navNodeIdentity(node: DatasetNavNode): string {
  return node.type === 'doc' && node.doc_id
    ? `doc:${node.doc_id}`
    : `cluster:${node.name}`;
}

type NavSearchForest = {
  roots: DatasetNavNode[];
  children: Record<string, DatasetNavNode[]>;
};

// searchPreloadDocIds lists the documents whose chapter trees mount together
// with the search results, in tree order. The results mount already expanded, so
// nothing would otherwise ask for the chapters that made them a hit.
//
// Every hit needs its chapter graph whichever half matched, so the whole graph is
// fetched — the response is not scoped by keywords — and the tree then renders
// each matched chapter's whole branch (matched_chapters) plus the ancestors that
// reach it, dropping the rows that neither matched nor hold a match.
//
// limit is optional and unbounded by default: one hit costs one structure-graph
// request, so a caller that caps it is trading completeness for that cost.
export function searchPreloadDocIds(
  items: DatasetNavNode[] | undefined,
  limit = Number.POSITIVE_INFINITY,
): string[] {
  if (limit <= 0) {
    return [];
  }
  const docIds: string[] = [];
  const seen = new Set<string>();
  for (const node of items ?? []) {
    const docId = node.doc_id;
    if (!node.matched || !docId || seen.has(docId)) {
      continue;
    }
    seen.add(docId);
    docIds.push(docId);
    if (docIds.length >= limit) {
      break;
    }
  }
  return docIds;
}

// nestNavSearchHits groups a search response into the tree its rows describe: a
// row whose parent edge points at another returned row becomes that row's child,
// everything else is a root. The backend returns every hit together with the
// cluster path above it, so this yields ONE tree per root cluster holding only
// the matched branches — instead of one top-level tree per hit, where a matching
// cluster's own matching subtrees showed up as trees beside it.
export function nestNavSearchHits(
  items: DatasetNavNode[] = [],
): NavSearchForest {
  const present = new Set(items.map(navNodeIdentity));
  const children: Record<string, DatasetNavNode[]> = {};
  const roots: DatasetNavNode[] = [];
  items.forEach((node) => {
    const parentKey = node.parent_kwd ? `cluster:${node.parent_kwd}` : '';
    if (parentKey && present.has(parentKey)) {
      const bucket = children[parentKey];
      if (bucket) {
        bucket.push(node);
      } else {
        children[parentKey] = [node];
      }
    } else {
      roots.push(node);
    }
  });
  return { roots, children };
}

// mountDocumentStructure attaches a document leaf's structure-graph children to
// its tree item, or a loading placeholder while the graph is being fetched.
//
// The search path passes pendingPlaceholder false: its branches mount already
// expanded (expandAll), so a pending row under every hit would sit there for
// good — the mount-time expansion never fires onExpand, which is what triggers
// the fetch.
function mountDocumentStructure(
  item: TreeDataItem,
  node: DatasetNavNode,
  id: string,
  options: BuildNavTreeDataOptions,
  { pendingPlaceholder = true } = {},
): void {
  const templates = options.structureMap[node.doc_id as string];
  if (!templates) {
    // Not fetched yet: the placeholder keeps the node rendered as an expandable
    // branch until the request resolves.
    item.hasChildren = true;
    if (pendingPlaceholder) {
      item.children = [
        { id: `${id}/__loading__`, name: options.loadingPlaceholder },
      ];
    }
    return;
  }
  // The chapters the search matched. The graph itself is fetched unfiltered (a
  // hit expands to the chapter tree it was found in), so these names are what
  // marks the rows AND what the tree is pruned to: each matched chapter keeps its
  // whole branch, the ancestors that reach it stay as the path, everything else
  // is dropped.
  const hitNames = node.matched_chapters?.length
    ? new Set(node.matched_chapters.map((name) => name.toLowerCase()))
    : undefined;
  const built = buildStructureTreeData(
    templates,
    id,
    (entity) =>
      options.onEntityClick?.(
        node,
        getEntityDisplayName(entity),
        getEntityDescription(entity),
      ),
    hitNames,
  );
  // Unresolvable names (the chapter rows the search read are titled differently
  // from the graph entities) would otherwise leave the hit expanding to nothing,
  // so the unpruned tree is the fallback: better the document's structure than an
  // empty hit.
  const children = hitNames ? pruneToMatchedRows(built) : built;
  const visible = children.length ? children : built;
  if (visible.length) {
    item.hasChildren = true;
    item.children = visible;
  }
  // No entity nodes: leave hasChildren unset so the node stays a leaf.
}

// buildNavSearchTreeData renders the pruned search forest. Branches come from
// the response, so expanding one fetches nothing; a matched document leaf still
// expands into its structure graph.
function buildNavSearchTreeData(
  nodes: DatasetNavNode[],
  forest: NavSearchForest,
  options: BuildNavTreeDataOptions,
  parentName: string | null,
  idPrefix: string,
): TreeDataItem[] {
  const { onNodeClick, onNodeExpand } = options;
  return nodes.map((node) => {
    const identity = navNodeIdentity(node);
    const id = idPrefix ? `${idPrefix}/${identity}` : identity;
    const item: TreeDataItem = {
      id,
      name: trim(node.name),
      // A document hit marks the document row (its summary matched); a
      // chapter-only hit leaves the row plain and the matched chapters are
      // marked inside the expanded tree instead — that tree is the whole chapter
      // tree either way. Cluster rows are path, never hits.
      highlighted: (node.matched && node.match_kind !== 'chapter') || undefined,
      onClick: () => onNodeClick(node, parentName),
    };

    const branches = forest.children[identity];
    if (branches?.length) {
      item.hasChildren = true;
      item.children = buildNavSearchTreeData(
        branches,
        forest,
        options,
        node.name,
        id,
      );
    } else if (node.doc_id) {
      item.onExpand = () => onNodeExpand(node);
      mountDocumentStructure(item, node, id, options, {
        pendingPlaceholder: false,
      });
    }

    return item;
  });
}

export function buildNavTreeData(
  items: DatasetNavNode[] = [],
  options: BuildNavTreeDataOptions,
  parentName: string | null = null,
  idPrefix = '',
): TreeDataItem[] {
  if (options.searchMode) {
    const forest = nestNavSearchHits(items);
    return buildNavSearchTreeData(
      forest.roots,
      forest,
      options,
      parentName,
      idPrefix,
    );
  }

  const {
    childrenMap,
    childrenErrorParents,
    onNodeClick,
    onNodeExpand,
    loadingPlaceholder,
    errorPlaceholder,
  } = options;

  return items.map((node) => {
    // Same identity the search forest uses, so a row keeps its id (and therefore
    // its expansion/selection state) whichever mode produced the list, and two
    // documents sharing a name stay two distinct rows.
    const identity = navNodeIdentity(node);
    const id = idPrefix ? `${idPrefix}/${identity}` : identity;
    const item: TreeDataItem = {
      id,
      name: trim(node.name),
      onClick: () => onNodeClick(node, parentName),
      onExpand: () => onNodeExpand(node),
    };

    if (node.has_children) {
      item.hasChildren = true;
      const children = childrenMap[node.name];
      if (childrenErrorParents?.[node.name]) {
        item.children = [{ id: `${id}/__error__`, name: errorPlaceholder }];
      } else if (children?.length) {
        item.children = buildNavTreeData(children, options, node.name, id);
      } else if (!children) {
        // Children not fetched yet: a placeholder keeps the node rendered as
        // an expandable branch until the request resolves.
        item.children = [{ id: `${id}/__loading__`, name: loadingPlaceholder }];
      }
      // Fetched but empty: leave children unset so the branch opens to nothing.
    } else if (node.doc_id) {
      // Document leaf: expandable into its structure graph entities.
      mountDocumentStructure(item, node, id, options);
    }

    return item;
  });
}
