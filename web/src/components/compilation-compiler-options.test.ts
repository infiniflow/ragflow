import { ICompilationTemplateBuiltin } from '@/interfaces/database/compilation-template';
import { buildBuiltinCompilerOptions } from './compilation-compiler-options';

function builtin(
  id: string,
  kind: string,
  displayName: string,
): ICompilationTemplateBuiltin {
  return {
    id,
    kind,
    display_name: displayName,
    description: '',
    config: {},
  } as ICompilationTemplateBuiltin;
}

describe('buildBuiltinCompilerOptions', () => {
  it('offers the memory compilers even when the palette request returns nothing', () => {
    const options = buildBuiltinCompilerOptions([]);
    expect(options.map((option) => option.value)).toEqual([
      'memory_notes',
      'memory_facts',
    ]);
    // The id is appended so a truncated display name still identifies the
    // compiler in the selector.
    expect(options.find((o) => o.value === 'memory_notes')?.label).toContain(
      '(memory_notes)',
    );
  });

  it('prefers the palette display name', () => {
    const options = buildBuiltinCompilerOptions([
      builtin('memory_notes', 'memory_notes', 'Renamed notes'),
    ]);
    expect(options.find((o) => o.value === 'memory_notes')?.label).toBe(
      'Renamed notes (memory_notes)',
    );
    // The shipped entry is not duplicated.
    expect(options.filter((o) => o.value === 'memory_notes')).toHaveLength(1);
  });

  it('ignores palette templates that are not shipped compilers', () => {
    const options = buildBuiltinCompilerOptions([
      builtin('tree', 'tree', 'Tree'),
      builtin('custom_compiler', 'knowledge_graph', 'Custom compiler'),
    ]);
    expect(options.map((option) => option.value)).toEqual([
      'memory_notes',
      'memory_facts',
    ]);
  });
});
