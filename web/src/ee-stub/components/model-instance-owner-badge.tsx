import type { ReactNode } from 'react';

type ModelInstanceOwnerBadgeProps = {
  isOwner?: boolean;
  userId?: string;
  nickname?: string;
};

/** Open source has no resource sharing, so instances are never labeled. */
export function ModelInstanceOwnerBadge({
  isOwner,
  userId,
  nickname,
}: ModelInstanceOwnerBadgeProps): ReactNode {
  // Props are intentionally ignored; the community build has no sharing.
  void isOwner;
  void userId;
  void nickname;
  return null;
}
