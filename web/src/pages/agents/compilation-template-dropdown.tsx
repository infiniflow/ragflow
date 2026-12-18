import {
  ConfirmDeleteDialog,
  ConfirmDeleteDialogNode,
} from '@/components/confirm-delete-dialog';
import { DeleteDropdownMenuItem } from '@/components/delete-dropdown-menu-item';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { ICompilationTemplateGroup } from '@/interfaces/database/compilation-template';
import { Trash2 } from 'lucide-react';
import { PropsWithChildren, useCallback } from 'react';
import { useTranslation } from 'react-i18next';

type CompilationTemplateDropdownProps = PropsWithChildren<{
  data: ICompilationTemplateGroup;
  onDelete: (id: string) => void;
}>;

export function CompilationTemplateDropdown({
  children,
  data,
  onDelete,
}: CompilationTemplateDropdownProps) {
  const { t } = useTranslation();

  const handleDelete = useCallback(() => {
    onDelete(data.id);
  }, [data.id, onDelete]);

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <div onClick={(e) => e.stopPropagation()}>{children}</div>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <ConfirmDeleteDialog
          title={t('knowledgeCompilation.deleteTemplateGroupTitle')}
          content={{
            title: t('knowledgeCompilation.deleteTemplateGroupDescription'),
            node: <ConfirmDeleteDialogNode name={data.name} />,
          }}
          onOk={handleDelete}
        >
          <DeleteDropdownMenuItem
            onSelect={(e) => e.preventDefault()}
            onClick={(e) => e.stopPropagation()}
          >
            {t('common.delete')}
            <Trash2 className="size-4" />
          </DeleteDropdownMenuItem>
        </ConfirmDeleteDialog>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
