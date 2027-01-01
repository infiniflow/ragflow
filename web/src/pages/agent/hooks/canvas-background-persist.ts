// A fetched graph has been applied for this load generation. The empty store
// left by a route change has a newer load epoch and must not be saved.
export function canvasGraphIsApplied(
  loadEpoch: number,
  appliedEpoch: number,
): boolean {
  return loadEpoch === appliedEpoch;
}

// A failed detail refresh leaves the previous variables in the cache. A later
// full-DSL save would put those variables back over a save that already landed.
export function detailRefreshFailed(
  state: { fetchStatus?: string; fetchFailureCount?: number } | undefined,
): boolean {
  if (!state) return false;
  return state.fetchStatus === 'idle' && (state.fetchFailureCount ?? 0) > 0;
}
