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
