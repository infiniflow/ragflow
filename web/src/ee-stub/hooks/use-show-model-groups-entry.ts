/**
 * Enterprise seam: open source has no model groups, so the integrations
 * model page never shows the Model groups entry.
 */
export function useShowModelGroupsEntry(): boolean {
  return false;
}
