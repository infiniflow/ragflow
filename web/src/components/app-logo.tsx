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
 *
 */

import { cn } from '@/lib/utils';
import { useIsDarkTheme } from './theme-provider';

const LightThemeLogoSrc = '/logo.svg';
const DarkThemeLogoSrc = '/logo-dark.svg';

export function useAppLogoSrc() {
  const isDarkTheme = useIsDarkTheme();

  return isDarkTheme ? DarkThemeLogoSrc : LightThemeLogoSrc;
}

export function AppLogo({
  className,
  alt = 'RAGFlow logo',
}: {
  className?: string;
  alt?: string;
}) {
  const logoSrc = useAppLogoSrc();

  return (
    <img src={logoSrc} alt={alt} className={cn('object-contain', className)} />
  );
}
