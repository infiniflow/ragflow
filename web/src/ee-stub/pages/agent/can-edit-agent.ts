/**
 * Enterprise seam for canvas edit permissions. Open source has no role or
 * collaborator permissions, so every user may edit and autosave the agent.
 */
export function useCanEditAgent(
  _operatorPermission: number,
  _tenantId?: string,
) {
  void _operatorPermission;
  void _tenantId;
  return true;
}

export function useCanManageAgent(
  _operatorPermission: number,
  _tenantId?: string,
) {
  void _operatorPermission;
  void _tenantId;
  return true;
}
