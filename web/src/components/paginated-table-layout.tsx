import { Table } from '@/components/ui/table';
import { cn } from '@/lib/utils';
import { PropsWithChildren, ReactNode } from 'react';

type PaginatedTableLayoutProps = PropsWithChildren<{
  pagination: ReactNode;
  footerLeading?: ReactNode;
  tableClassName?: string;
  // Floats above the footer, clear of its text and pagination.
  floatingBar?: ReactNode;
}>;

export function PaginatedTableLayout({
  children,
  pagination,
  footerLeading,
  tableClassName,
  floatingBar,
}: PaginatedTableLayoutProps) {
  return (
    <div className="w-full flex-1 min-h-0 flex flex-col">
      <Table
        rootClassName={cn(
          'flex-1 min-h-0',
          // Keep the table's own scrollbar clear of the floating bar's.
          floatingBar ? 'mb-10 pb-16' : 'mb-4',
        )}
        className={tableClassName}
      >
        {children}
      </Table>
      <div className="relative mt-auto shrink-0 flex items-center justify-end gap-4 pb-5">
        {footerLeading && <div className="min-w-0 flex-1">{footerLeading}</div>}
        <div className="ml-auto shrink-0">{pagination}</div>
        {floatingBar}
      </div>
    </div>
  );
}
