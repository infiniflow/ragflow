/**
 * Enterprise seam: open source has no model groups, so the integrations
 * model page never shows the Model groups entry.
 */
export function useShowModelGroupsEntry(): boolean {
  return false;
}

/** Open source does not show the model-type filter. */
export function useShowModelTypeFilter(): boolean {
  return false;
}
