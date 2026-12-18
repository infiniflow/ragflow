import { ReactNode } from 'react';

type SearchDropdownGuardProps = {
  resourceId: string;
  canManage: boolean;
  showPrivilegeModal(): void;
  manageItems: ReactNode;
  deleteItems: ReactNode;
};

export function useCanManageSearch(
  _operatorPermission = 0,
  _tenantId?: string,
) {
  void _tenantId;
  return true;
}

/**
 * Enterprise seam for the search-app dropdown. Open source has no collaborator
 * permissions, so every action the shared file provides is rendered as-is.
 */
export function SearchDropdownGuard({
  manageItems,
  deleteItems,
}: SearchDropdownGuardProps) {
  return (
    <>
      {manageItems}
      {deleteItems}
    </>
  );
}
