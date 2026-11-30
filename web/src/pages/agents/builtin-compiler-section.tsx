import { CardContainer } from '@/components/card-container';
import { useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { BuiltinCompilerCard } from './builtin-compiler-card';
import { BuiltinCompilerDetail } from './builtin-compiler-detail';
import {
  IBuiltinCompilerItem,
  useBuiltinCompilerItems,
} from './builtin-compiler-list';

/**
 * BuiltinCompilerSection renders the built-in compiler catalog after the user's
 * own compilation operators. Mirrors BuiltinPipelineSection: it owns the palette
 * query so the request is issued only when the Compiler tab is mounted, and the
 * cards use the same responsive CardContainer grid.
 */
export function BuiltinCompilerSection({
  canvasCategory,
  searchString,
  showDivider,
}: {
  canvasCategory: string;
  searchString?: string;
  showDivider?: boolean;
}) {
  const { t } = useTranslation();
  const { items } = useBuiltinCompilerItems(canvasCategory, searchString);
  const [selected, setSelected] = useState<IBuiltinCompilerItem | null>(null);

  const handleOpenChange = useCallback((open: boolean) => {
    if (!open) {
      setSelected(null);
    }
  }, []);

  if (items.length === 0) {
    return null;
  }

  return (
    <section
      className="mt-6 col-span-full"
      data-testid="builtin-compiler-section"
    >
      {showDivider && <div className="border-t border-line-divider my-2" />}
      <h2 className="text-sm font-medium text-text-secondary mb-3">
        {t('knowledgeConfiguration.builtInCompilers')}
      </h2>
      <CardContainer>
        {items.map((item) => (
          <BuiltinCompilerCard key={item.id} data={item} onView={setSelected} />
        ))}
      </CardContainer>
      <BuiltinCompilerDetail
        compiler={selected}
        open={Boolean(selected)}
        onOpenChange={handleOpenChange}
      />
    </section>
  );
}
