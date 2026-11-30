import { BUILTIN_COMPILER_OPTIONS } from '@/constants/compilation';
import { useFetchBuiltinCompilationTemplates } from '@/hooks/use-compilation-template-request';
import { AgentListItemType } from '@/interfaces/database/agent';
import { ICompilationTemplateBuiltin } from '@/interfaces/database/compilation-template';
import { useMemo } from 'react';

export interface IBuiltinCompilerItem {
  id: string;
  kind: string;
  display_name: string;
  description?: string;
}

/**
 * Built-in compilers belong to the Compiler tab: they are the operators a
 * compilation template group is built from. They ship with the product, belong
 * to no tenant and cannot be edited, so they are rendered as a read-only
 * section next to the user's own operators.
 */
export function shouldShowBuiltinCompilerForCategory(
  canvasCategory: string,
): boolean {
  return canvasCategory === AgentListItemType.CompilationTemplateGroup;
}

/**
 * Merges the palette response with the shipped compiler list, keyed by id. The
 * section must not vanish when the palette request fails or returns nothing —
 * that is indistinguishable from "no built-in compilers exist".
 *
 * Only shipped ids are kept: the palette also lists the operators a template
 * group is built from, which are not shipped compilers and must not be
 * advertised as such here.
 */
export function mergeBuiltinCompilers(
  fromApi: ICompilationTemplateBuiltin[],
): IBuiltinCompilerItem[] {
  const byId = new Map<string, IBuiltinCompilerItem>();
  BUILTIN_COMPILER_OPTIONS.forEach((compiler) =>
    byId.set(compiler.id, {
      id: compiler.id,
      kind: compiler.kind,
      display_name: compiler.displayName,
    }),
  );
  fromApi.forEach((template) => {
    if (!template?.id || !byId.has(template.id)) {
      return;
    }
    byId.set(template.id, {
      ...byId.get(template.id),
      id: template.id,
      kind: template.kind || byId.get(template.id)?.kind || '',
      display_name:
        template.display_name || byId.get(template.id)?.display_name || '',
      description: template.description,
    });
  });
  return Array.from(byId.values());
}

export function filterBuiltinCompilerByKeyword(
  items: IBuiltinCompilerItem[],
  keywords?: string,
): IBuiltinCompilerItem[] {
  if (!keywords || keywords.trim() === '') {
    return items;
  }
  const kw = keywords.trim().toLowerCase();
  return items.filter(
    (item) =>
      item.display_name.toLowerCase().includes(kw) ||
      item.id.toLowerCase().includes(kw) ||
      (item.description ?? '').toLowerCase().includes(kw),
  );
}

export function useBuiltinCompilerItems(
  canvasCategory: string,
  searchString?: string,
): { items: IBuiltinCompilerItem[]; loading: boolean } {
  const { data: builtins, loading } = useFetchBuiltinCompilationTemplates();

  const items = useMemo(() => {
    if (!shouldShowBuiltinCompilerForCategory(canvasCategory)) {
      return [];
    }
    return filterBuiltinCompilerByKeyword(
      mergeBuiltinCompilers(builtins ?? []),
      searchString,
    );
  }, [builtins, canvasCategory, searchString]);

  return { items, loading };
}
