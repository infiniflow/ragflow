import type { LucideIcon } from 'lucide-react';

/**
 * Lucide icons for operators that only exist in the enterprise edition.
 *
 * The shared `OperatorIcon` falls back to this registry for operators that no
 * shared icon map covers. Open source ships it empty.
 */
export const EnterpriseOperatorIconMap: Record<string, LucideIcon> = {};
