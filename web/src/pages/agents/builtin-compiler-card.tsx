import { HomeCard } from '@/components/home-card';
import { useSidebarCollapse } from '@/layouts/components/app-sidebar/use-sidebar-collapse';
import { useCallback } from 'react';
import { useTranslation } from 'react-i18next';
import { IBuiltinCompilerItem } from './builtin-compiler-list';

/**
 * BuiltinCompilerCard renders one compiler shipped with the product in the
 * Compiler tab. The compiler is a product asset shared by every tenant, so the
 * card opens a read-only detail where it can be inspected and copied — never
 * edited in place.
 */
export function BuiltinCompilerCard({
  data,
  onView,
}: {
  data: IBuiltinCompilerItem;
  onView: (compiler: IBuiltinCompilerItem) => void;
}) {
  const { t } = useTranslation();
  const { setCollapsed: setPrimarySidebarCollapsed } = useSidebarCollapse();

  const handleCardClick = useCallback(() => {
    setPrimarySidebarCollapsed(true);
    onView(data);
  }, [data, onView, setPrimarySidebarCollapsed]);

  return (
    <HomeCard
      testId="builtin-compiler-card"
      data={{
        name: data.display_name || data.id,
        description: data.description || data.kind || data.id,
      }}
      onClick={handleCardClick}
      moreDropdown={
        <span
          className="px-2 py-1 text-xs text-text-disabled"
          title={t('knowledgeConfiguration.builtinCompilers')}
        >
          {t('knowledgeConfiguration.builtin')}
        </span>
      }
    />
  );
}
