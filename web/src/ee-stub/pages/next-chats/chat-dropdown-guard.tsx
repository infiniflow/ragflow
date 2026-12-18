import { ReactNode } from 'react';

type ChatDropdownGuardProps = {
  resourceId: string;
  showPrivilegeModal(): void;
  canManage: boolean;
  canDelete: boolean;
  canShare: boolean;
  manageItems: ReactNode;
  deleteItems: ReactNode;
};

/**
 * Enterprise seam for the chat dropdown. Open source has no collaborator
 * permissions, so every action the shared file provides is rendered as-is.
 */
export function ChatDropdownGuard({
  canManage,
  canDelete,
  manageItems,
  deleteItems,
}: ChatDropdownGuardProps) {
  return (
    <>
      {canManage && manageItems}
      {canDelete && deleteItems}
    </>
  );
}
