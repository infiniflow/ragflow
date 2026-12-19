import { DirectionProvider } from '@radix-ui/react-direction';
import type { PropsWithChildren } from 'react';
import { useTranslation } from 'react-i18next';
import { persianDirection } from '@/utils/persian-direction';
import './persian-direction-provider.css';

export function PersianDirectionProvider({ children }: PropsWithChildren) {
  const { i18n } = useTranslation(undefined, { useSuspense: false });

  return (
    <DirectionProvider dir={persianDirection(i18n.resolvedLanguage)}>
      {children}
    </DirectionProvider>
  );
}
