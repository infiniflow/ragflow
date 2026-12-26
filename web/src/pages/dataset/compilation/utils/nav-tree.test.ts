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

import { adaptTreeToTreeData } from '@/components/structure-graph/adapters';
import { CompilationTemplateKind } from '@/constants/compilation';

import {
  buildNavTreeData,
  nestNavSearchHits,
  searchPreloadDocIds,
} from './nav-tree';

jest.mock('@/components/structure-graph/adapters', () => ({
  adaptPageIndexToTreeData: jest.fn(() => []),
  adaptTreeToTreeData: jest.fn(() => []),
  getEntityDisplayName: jest.fn((entity) => entity.name ?? ''),
}));

function cluster(name: string) {
  return {
    name,
    description: '',
    doc_count: 1,
    type: 'cluster',
    has_children: true,
  };
}

const TreeOptions = {
  structureMap: {},
  onNodeClick: jest.fn(),
  onNodeExpand: jest.fn(),
  loadingPlaceholder: 'Loading...',
  errorPlaceholder: 'Failed to load child nodes',
};

describe('buildNavTreeData', () => {
  it('renders an error placeholder when a child load failed', () => {
    const data = buildNavTreeData([cluster('cluster-a')], {
      ...TreeOptions,
      childrenMap: {},
      childrenErrorParents: { 'cluster-a': true },
    });

    expect(data[0].children).toEqual([
      { id: 'cluster:cluster-a/__error__', name: 'Failed to load child nodes' },
    ]);
  });

  it('keys rows by the node type, not by their display name', () => {
    // Two documents with the same file name in the same cluster, plus a cluster
    // whose name equals a document's: ids must still be unique, and a document
    // stays a document even though it renders as a branch (it has chapters).
    const data = buildNavTreeData(
      [
        cluster('苏轼'),
        { ...doc('d1', '苏轼', 'root', false), has_children: true },
        { ...doc('d2', '苏轼', 'root', false), has_children: true },
      ],
      { ...TreeOptions, childrenMap: {} },
    );

    expect(data.map((item) => item.id)).toEqual([
      'cluster:苏轼',
      'doc:d1',
      'doc:d2',
    ]);
  });

  it('does not keep the loading placeholder after an empty child list is cached', () => {
    const data = buildNavTreeData([cluster('cluster-a')], {
      ...TreeOptions,
      childrenMap: { 'cluster-a': [] },
    });

    expect(data[0].children).toBeUndefined();
  });
});

function doc(
  docId: string,
  name: string,
  parentKwd: string,
  matched = true,
  matchKind?: 'doc' | 'chapter' | 'both',
) {
  return {
    name,
    description: '',
    doc_count: 1,
    type: 'doc',
    doc_id: docId,
    has_children: false,
    parent_kwd: parentKwd,
    matched,
    match_kind: matchKind,
  };
}

function clusterIn(name: string, parentKwd: string, docCount = 1) {
  return {
    name,
    description: '',
    doc_count: docCount,
    type: 'cluster',
    has_children: true,
    parent_kwd: parentKwd,
    matched: false,
  };
}

describe('nestNavSearchHits', () => {
  it('turns the flat hits plus their cluster path into a forest', () => {
    const { roots, children } = nestNavSearchHits([
      clusterIn('三国 11111111', 'root'),
      clusterIn('名将 22222222', '三国 11111111'),
      doc('d1', '三国人物.pdf', '名将 22222222'),
      doc('d2', '其他.pdf', '三国 11111111'),
    ]);

    expect(roots.map((node) => node.name)).toEqual(['三国 11111111']);
    expect(children['cluster:三国 11111111'].map((node) => node.name)).toEqual([
      '名将 22222222',
      '其他.pdf',
    ]);
    expect(children['cluster:名将 22222222'].map((node) => node.name)).toEqual([
      '三国人物.pdf',
    ]);
  });

  it('keeps a hit whose parent is not in the result set as its own root', () => {
    const { roots, children } = nestNavSearchHits([
      doc('d9', '孤儿.pdf', 'missing-cluster'),
    ]);

    expect(roots.map((node) => node.name)).toEqual(['孤儿.pdf']);
    expect(children).toEqual({});
  });
});

describe('searchPreloadDocIds', () => {
  it('lists every hit whichever half matched, skipping clusters', () => {
    // Every hit expands to its whole chapter tree, so the kind of match does not
    // change what gets preloaded.
    expect(
      searchPreloadDocIds(
        [
          clusterIn('三国 11111111', 'root'),
          doc('d1', '三国人物.pdf', '三国 11111111', true, 'doc'),
          doc('d2', '高氏墓志.pdf', '三国 11111111', true, 'chapter'),
          doc('d3', '其他.pdf', 'root', false),
        ],
        5,
      ),
    ).toEqual(['d1', 'd2']);
  });

  it('keeps tree order and drops a duplicated document', () => {
    expect(
      searchPreloadDocIds(
        [
          doc('d2', 'b.pdf', 'root', true, 'chapter'),
          doc('d1', 'a.pdf', 'root', true, 'doc'),
          doc('d2', 'b.pdf', 'root', true, 'chapter'),
        ],
        5,
      ),
    ).toEqual(['d2', 'd1']);
  });

  it('caps the preload at the limit and tolerates a missing list', () => {
    const items = ['d1', 'd2', 'd3', 'd4', 'd5', 'd6', 'd7'].map((id) =>
      doc(id, `${id}.pdf`, 'root', true, id === 'd2' ? 'chapter' : 'doc'),
    );

    expect(searchPreloadDocIds(items, 5)).toEqual([
      'd1',
      'd2',
      'd3',
      'd4',
      'd5',
    ]);
    expect(searchPreloadDocIds(items, 0)).toEqual([]);
    expect(searchPreloadDocIds(undefined, 5)).toEqual([]);
  });

  it('preloads every hit when no limit is given', () => {
    const items = ['d1', 'd2', 'd3', 'd4', 'd5', 'd6', 'd7'].map((id) =>
      doc(id, `${id}.pdf`, 'root', true),
    );

    expect(searchPreloadDocIds(items)).toEqual(
      items.map((node) => node.doc_id),
    );
  });
});

describe('buildNavTreeData (search mode)', () => {
  const SearchOptions = { ...TreeOptions, childrenMap: {}, searchMode: true };

  it('renders ONE tree per root cluster holding only the matched branches', () => {
    const data = buildNavTreeData(
      [
        clusterIn('三国 11111111', 'root', 2),
        clusterIn('名将 22222222', '三国 11111111'),
        doc('d1', '三国人物.pdf', '名将 22222222'),
        doc('d2', '其他.pdf', '三国 11111111'),
      ],
      SearchOptions,
    );

    expect(data).toHaveLength(1);
    expect(data[0].id).toBe('cluster:三国 11111111');
    expect(data[0].hasChildren).toBe(true);
    // Child ids are prefixed with the parent's id so they stay unique across
    // the forest.
    expect(data[0].children?.map((child) => child.id)).toEqual([
      'cluster:三国 11111111/cluster:名将 22222222',
      'cluster:三国 11111111/doc:d2',
    ]);
    // The deeper match sits under its matched ancestor, not beside it.
    expect(data[0].children?.[0].children?.map((child) => child.id)).toEqual([
      'cluster:三国 11111111/cluster:名将 22222222/doc:d1',
    ]);
  });

  it('highlights the row that actually matched', () => {
    // A document hit marks its own row. A chapter-only hit leaves the row plain
    // — the match lives in the expanded chapters — and "both" is a document hit.
    const data = buildNavTreeData(
      [
        doc('d1', 'a.pdf', 'root', true, 'doc'),
        doc('d2', 'b.pdf', 'root', true, 'chapter'),
        doc('d3', 'c.pdf', 'root', true, 'both'),
        doc('d4', 'd.pdf', 'root', false),
      ],
      SearchOptions,
    );

    expect(data.map((node) => [node.id, node.highlighted])).toEqual([
      ['doc:d1', true],
      ['doc:d2', undefined],
      ['doc:d3', true],
      ['doc:d4', undefined],
    ]);
  });

  it('does not mount a pending structure placeholder under a matched leaf', () => {
    // The branches mount already expanded, so a placeholder would never be
    // replaced (mount-time expansion fires no onExpand, which fetches the graph).
    const data = buildNavTreeData([doc('d1', '三国人物.pdf', 'root')], {
      ...SearchOptions,
      structureMap: {},
    });

    expect(data).toHaveLength(1);
    expect(data[0].children).toBeUndefined();
    expect(data[0].onExpand).toEqual(expect.any(Function));
  });

  it('mounts the fetched structure graph under a matched leaf', () => {
    jest
      .mocked(adaptTreeToTreeData)
      .mockReturnValueOnce([
        { id: 'e1', name: '刘备', children: [{ id: 'e2', name: '关羽' }] },
      ]);
    const onEntityClick = jest.fn();
    const data = buildNavTreeData([doc('d1', '三国人物.pdf', 'root')], {
      ...SearchOptions,
      onEntityClick,
      structureMap: {
        d1: [
          {
            template_id: 't1',
            template_name: '结构树',
            kind: CompilationTemplateKind.Tree,
            entities: [
              // The keyword mode flags the entities the keywords matched; the
              // neighbours it returns for context stay unmarked.
              {
                id: 'e1',
                name: '刘备',
                description: '蜀汉开国皇帝',
                matched: true,
              },
              { id: 'e2', name: '关羽' },
            ],
            relations: [],
          },
        ],
      },
    });

    expect(data).toHaveLength(1);
    expect(data[0].hasChildren).toBe(true);
    // Adapter ids are re-prefixed as <document id>/<template id>/<entity id>, so
    // they stay unique across the forest, and the hit stays expandable.
    expect(data[0].children?.map((child) => child.id)).toEqual([
      'doc:d1/t1/e1',
    ]);
    expect(data[0].children?.[0].children?.map((child) => child.id)).toEqual([
      'doc:d1/t1/e2',
    ]);
    // The matched chapter is marked, its context row is not.
    expect(data[0].children?.[0].highlighted).toBe(true);
    expect(data[0].children?.[0].children?.[0].highlighted).toBeUndefined();
    expect(data[0].onExpand).toEqual(expect.any(Function));
    // Clicking an entity reports its document, display name and description —
    // the same payload the non-search tree sends.
    data[0].children?.[0].onClick?.();
    expect(onEntityClick).toHaveBeenCalledWith(
      expect.objectContaining({ doc_id: 'd1' }),
      '刘备',
      '蜀汉开国皇帝',
    );
  });

  it('marks the matched chapters of a both hit that expands unscoped', () => {
    // A "both" hit expands to the WHOLE chapter tree, so the structure response
    // carries no per-entity match flags (nothing was filtered); the search's
    // matched chapter names are what mark the rows then. Names compare
    // case-insensitively because the writer stores them lowercased.
    jest
      .mocked(adaptTreeToTreeData)
      .mockReturnValueOnce([
        { id: 'e1', name: '刘备', children: [{ id: 'e2', name: '关羽' }] },
      ]);
    const data = buildNavTreeData(
      [
        {
          ...doc('d1', '三国人物.pdf', 'root', true, 'both'),
          matched_chapters: ['关羽'],
        },
      ],
      {
        ...SearchOptions,
        structureMap: {
          d1: [
            {
              template_id: 't1',
              template_name: '结构树',
              kind: CompilationTemplateKind.Tree,
              entities: [
                { id: 'e1', name: '刘备' },
                { id: 'e2', name: '关羽' },
              ],
              relations: [],
            },
          ],
        },
      },
    );

    // Both halves matched, so both levels are marked: the document row and the
    // chapter that matched. The unmatched ancestor stays only to hold the hit.
    expect(data[0].highlighted).toBe(true);
    expect(data[0].children?.[0].highlighted).toBeUndefined();
    expect(data[0].children?.[0].children?.[0].highlighted).toBe(true);
  });

  it('keeps a matched chapter whole and drops the branches beside it', () => {
    // A hit is the root of the evidence: its own section is shown complete, so an
    // unmatched subsection under it stays (unmarked). Rows beside it — a sibling
    // that matched nothing — are pruned, and an unmatched ancestor keeps only the
    // path down to the hit, not its other branches.
    jest.mocked(adaptTreeToTreeData).mockReturnValueOnce([
      {
        id: 'e0',
        name: '苏轼',
        children: [
          { id: 'e1', name: '苏轼的生辰、性情与苏序家世' },
          {
            id: 'e2',
            name: '苏轼生平年表与贬谪经历',
            children: [
              { id: 'e21', name: '苏轼从湖州入狱、黄州' },
              { id: 'e22', name: '苏轼晚年归宿与身后荣辱' },
            ],
          },
          { id: 'e3', name: '苏轼生平中的家庭、科举与地方任职' },
        ],
      },
    ]);
    const data = buildNavTreeData(
      [
        {
          ...doc('d1', '苏轼.pdf', 'root', true, 'chapter'),
          matched_chapters: ['苏轼生平年表与贬谪经历', '苏轼从湖州入狱、黄州'],
        },
      ],
      {
        ...SearchOptions,
        structureMap: {
          d1: [
            {
              template_id: 't1',
              template_name: '结构树',
              kind: CompilationTemplateKind.Tree,
              entities: [
                { id: 'e0', name: '苏轼' },
                { id: 'e1', name: '苏轼的生辰、性情与苏序家世' },
                { id: 'e2', name: '苏轼生平年表与贬谪经历' },
                { id: 'e21', name: '苏轼从湖州入狱、黄州' },
                { id: 'e22', name: '苏轼晚年归宿与身后荣辱' },
                { id: 'e3', name: '苏轼生平中的家庭、科举与地方任职' },
              ],
              relations: [],
            },
          ],
        },
      },
    );

    const ids = (items?: { id: string }[]) => items?.map((item) => item.id);
    // 生辰/家庭那些命中一级之外的兄弟整枝消失，苏轼只是通往命中的路径。
    expect(ids(data[0].children)).toEqual(['doc:d1/t1/e0']);
    expect(ids(data[0].children?.[0].children)).toEqual(['doc:d1/t1/e2']);
    // 命中的「生平年表」整枝保留：命中的「从湖州入狱」和未命中的「晚年归宿」都在。
    expect(ids(data[0].children?.[0].children?.[0].children)).toEqual([
      'doc:d1/t1/e21',
      'doc:d1/t1/e22',
    ]);
    expect(
      data[0].children?.[0].children?.[0].children?.[1].highlighted,
    ).toBeUndefined();
    // 命中的叶子没有下级，仍是叶子（不是空的可展开分支）。
    expect(
      data[0].children?.[0].children?.[0].children?.[0].children,
    ).toBeUndefined();
    expect(
      data[0].children?.[0].children?.[0].children?.[0].hasChildren,
    ).toBeUndefined();
  });

  it('falls back to the whole chapter tree when no name resolves', () => {
    // A hit whose matched names match no graph entity would otherwise expand to
    // nothing; the document's structure is the better answer.
    jest
      .mocked(adaptTreeToTreeData)
      .mockReturnValueOnce([{ id: 'e1', name: '刘备' }]);
    const data = buildNavTreeData(
      [
        {
          ...doc('d1', '三国人物.pdf', 'root', true, 'chapter'),
          matched_chapters: ['不存在的章节'],
        },
      ],
      {
        ...SearchOptions,
        structureMap: {
          d1: [
            {
              template_id: 't1',
              template_name: '结构树',
              kind: CompilationTemplateKind.Tree,
              entities: [{ id: 'e1', name: '刘备' }],
              relations: [],
            },
          ],
        },
      },
    );

    expect(data[0].children?.map((child) => child.id)).toEqual([
      'doc:d1/t1/e1',
    ]);
  });

  it('leaves the matched leaf a leaf when the fetched graph holds no entity', () => {
    // The adapter is mocked to return no items, so a fetched-but-empty graph
    // renders no children instead of an empty expandable branch.
    const data = buildNavTreeData([doc('d1', '三国人物.pdf', 'root')], {
      ...SearchOptions,
      structureMap: {
        d1: [
          {
            template_id: 't1',
            template_name: '结构树',
            kind: CompilationTemplateKind.Tree,
            entities: [],
            relations: [],
          },
        ],
      },
    });

    expect(data[0].children).toBeUndefined();
    expect(data[0].onExpand).toEqual(expect.any(Function));
  });
});
