import { HomeCard } from '@/components/home-card';
import { MoreButton } from '@/components/more-button';
import { Badge } from '@/components/ui/badge';
import { ICompilationTemplateGroup } from '@/interfaces/database/compilation-template';
import { formatKindLabel } from '@/utils/compilation-template-util';
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';

import { CompilationTemplateDropdown } from './compilation-template-dropdown';

type CompilationTemplateCardProps = {
  data: ICompilationTemplateGroup;
  onClick?: () => void;
  onDelete: (id: string) => void;
};

export function CompilationTemplateCard({
  data,
  onClick,
  onDelete,
}: CompilationTemplateCardProps) {
  const { t } = useTranslation();
  const kinds = useMemo(
    () => Array.from(new Set((data.templates ?? []).map((item) => item.kind))),
    [data.templates],
  );

  return (
    <HomeCard
      data={data}
      showReleaseTime
      onClick={onClick}
      moreDropdown={
        <CompilationTemplateDropdown data={data} onDelete={onDelete}>
          <MoreButton />
        </CompilationTemplateDropdown>
      }
      extra={
        kinds.length > 0 ? (
          <div className="flex flex-wrap gap-2 mt-2">
            {kinds.map((kind) => (
              <Badge key={kind} variant="secondary">
                {formatKindLabel(t, kind)}
              </Badge>
            ))}
          </div>
        ) : null
      }
    />
  );
}
