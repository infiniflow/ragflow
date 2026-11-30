import { AgentListItemType } from '@/interfaces/database/agent';
import {
  filterBuiltinCompilerByKeyword,
  mergeBuiltinCompilers,
  shouldShowBuiltinCompilerForCategory,
} from './builtin-compiler-list';

describe('mergeBuiltinCompilers', () => {
  it('keeps the shipped memory compilers when the palette is empty', () => {
    expect(mergeBuiltinCompilers([]).map((item) => item.id)).toEqual([
      'memory_notes',
      'memory_facts',
    ]);
  });

  it('prefers the palette display name and description', () => {
    const items = mergeBuiltinCompilers([
      {
        id: 'memory_notes',
        kind: 'memory_notes',
        display_name: 'Notes from palette',
        description: 'palette description',
        config: {},
      } as any,
    ]);
    expect(items.find((item) => item.id === 'memory_notes')).toMatchObject({
      display_name: 'Notes from palette',
      description: 'palette description',
    });
  });

  it('ignores palette templates that are not shipped compilers', () => {
    const items = mergeBuiltinCompilers([
      { id: 'tree', kind: 'tree', display_name: 'Tree', config: {} } as any,
      {
        id: 'custom_enricher',
        kind: 'custom_enricher',
        display_name: 'Custom enricher',
        config: {},
      } as any,
    ]);
    expect(items.map((item) => item.id)).toEqual([
      'memory_notes',
      'memory_facts',
    ]);
  });

  it('filters by name, id and description', () => {
    const items = mergeBuiltinCompilers([]);
    expect(
      filterBuiltinCompilerByKeyword(items, 'notes').map((i) => i.id),
    ).toEqual(['memory_notes']);
    expect(
      filterBuiltinCompilerByKeyword(items, 'memory').map((i) => i.id),
    ).toEqual(['memory_notes', 'memory_facts']);
    expect(filterBuiltinCompilerByKeyword(items, 'zzz-no-match')).toHaveLength(
      0,
    );
    expect(filterBuiltinCompilerByKeyword(items, '')).toHaveLength(
      items.length,
    );
  });
});

describe('shouldShowBuiltinCompilerForCategory', () => {
  it('is the Compiler tab only', () => {
    expect(
      shouldShowBuiltinCompilerForCategory(
        AgentListItemType.CompilationTemplateGroup,
      ),
    ).toBe(true);
    expect(shouldShowBuiltinCompilerForCategory('dataflow_canvas')).toBe(false);
    expect(shouldShowBuiltinCompilerForCategory('agent_canvas')).toBe(false);
  });
});
