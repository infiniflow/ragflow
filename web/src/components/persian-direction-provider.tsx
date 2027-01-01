/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import { DirectionProvider } from '@radix-ui/react-direction';
import { useCallback, useSyncExternalStore } from 'react';
import type { PropsWithChildren } from 'react';
import { useTranslation } from 'react-i18next';
import { persianDirection } from '@/utils/persian-direction';
import './persian-direction-provider.css';

export function PersianDirectionProvider({ children }: PropsWithChildren) {
  const { i18n } = useTranslation(undefined, { useSuspense: false });

  const subscribe = useCallback(
    (onStoreChange: () => void) => {
      i18n.on('languageChanged', onStoreChange);
      return () => i18n.off('languageChanged', onStoreChange);
    },
    [i18n],
  );
  const getDirection = () => persianDirection(i18n.resolvedLanguage);
  const direction = useSyncExternalStore(subscribe, getDirection, getDirection);

  return <DirectionProvider dir={direction}>{children}</DirectionProvider>;
}
