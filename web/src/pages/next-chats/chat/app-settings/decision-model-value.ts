/**
 * The chat's decision model inherits the tenant default when the chat row has
 * no override. The settings form shows that effective default so the field is
 * not blank after creating a chat, while the submit path maps an untouched
 * default back to null to keep the chat following later default changes.
 */
export function resolveDecisionModelFormValue(
  persistedId: string | null | undefined,
  defaultId: string,
): string | null {
  return persistedId || defaultId || null;
}

export function resolveDecisionModelSubmitValue(
  value: string | null | undefined,
  defaultId: string,
  persistedId: string | null | undefined,
): string | null {
  if (!value) {
    return null;
  }
  if (!persistedId && value === defaultId) {
    return null;
  }
  return value;
}
