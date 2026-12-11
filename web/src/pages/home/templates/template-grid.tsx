import { CardContainer } from '@/components/card-container';
import { CardSkeleton } from '@/components/ui/skeleton';
import { PropsWithChildren } from 'react';
import { useTranslation } from 'react-i18next';

const TemplateSkeletonCount = 6;

type TemplateGridProps = PropsWithChildren<{
  loading: boolean;
  isEmpty: boolean;
}>;

export function TemplateGrid({
  loading,
  isEmpty,
  children,
}: TemplateGridProps) {
  const { t } = useTranslation();

  if (loading) {
    return (
      <>
        <p className="sr-only" role="status">
          {t('home.loading')}
        </p>
        <CardContainer className="gap-4 auto-rows-fr" showBottomSpacer={false}>
          {Array.from({ length: TemplateSkeletonCount }, (_, index) => (
            <CardSkeleton key={index} />
          ))}
        </CardContainer>
      </>
    );
  }

  if (isEmpty) {
    return (
      <p className="py-8 text-sm text-text-secondary" role="status">
        {t('home.noTemplates')}
      </p>
    );
  }

  return (
    <CardContainer className="gap-4 auto-rows-fr" showBottomSpacer={false}>
      {children}
    </CardContainer>
  );
}
