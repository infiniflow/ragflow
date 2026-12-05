import {
  SecondarySidebar,
  SecondarySidebarMenu,
} from '@/components/secondary-sidebar';
import { useFilesSidebarExtraItems } from '@/ee/hooks/use-files-sidebar-extra-items';
import { Routes } from '@/routes';
import { LucideFolderOpen } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { useMatch } from 'react-router';

type FilesSidebarProps = {
  onCollapse: () => void;
  onMenuSelect: () => void;
};

export function FilesSidebar({ onCollapse, onMenuSelect }: FilesSidebarProps) {
  const { t } = useTranslation();
  const title = t('sidebar.library');
  const isAllFiles = Boolean(useMatch({ path: Routes.Files, end: true }));
  const extraItems = useFilesSidebarExtraItems();
  const hasActiveExtraItem = extraItems.some((item) => item.active);
  const items = [
    {
      key: Routes.Files,
      icon: <LucideFolderOpen className="size-4 shrink-0" />,
      label: t('fileManager.allFiles'),
      active: isAllFiles && !hasActiveExtraItem,
      to: Routes.Files,
      onSelect: onMenuSelect,
    },
    ...extraItems.map((item) => ({ ...item, onSelect: onMenuSelect })),
  ];

  return (
    <SecondarySidebar title={title} onCollapse={onCollapse}>
      <SecondarySidebarMenu items={items} navigationLabel={title} />
    </SecondarySidebar>
  );
}
