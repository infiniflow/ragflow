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

import { HomeCard } from '@/components/home-card';
import { Button } from '@/components/ui/button';
import { TemplateCardLayout } from '@/constants/template-card';
import { IFlowTemplate } from '@/interfaces/database/agent';
import { cn } from '@/lib/utils';
import { useCallback } from 'react';
import { useTranslation } from 'react-i18next';

type TemplateCardProps = {
  name: string;
  description?: string;
  avatar?: string;
  onUse: () => void;
  layout?: TemplateCardLayout;
};

export function TemplateCard({
  name,
  description,
  avatar,
  onUse,
  layout = TemplateCardLayout.HeaderAction,
}: TemplateCardProps) {
  const { t } = useTranslation();
  const isFooterAction = layout === TemplateCardLayout.FooterAction;

  const useButton = (
    <Button
      size="sm"
      className={cn(
        'pointer-events-none opacity-0 transition-opacity group-hover:pointer-events-auto group-hover:opacity-100 group-focus-within:pointer-events-auto group-focus-within:opacity-100',
        isFooterAction && 'h-8 w-28',
      )}
      onClick={onUse}
    >
      {t('flow.useTemplate')}
    </Button>
  );

  return (
    <HomeCard
      testId="template-card"
      data={{ name, description, avatar }}
      descriptionClassName={
        isFooterAction
          ? 'line-clamp-3 whitespace-normal break-words text-text-secondary'
          : undefined
      }
      className={isFooterAction ? 'relative' : undefined}
      contentClassName={isFooterAction ? 'w-full' : undefined}
      moreDropdown={isFooterAction ? null : useButton}
      extra={
        isFooterAction ? (
          <div className="pointer-events-none absolute inset-x-0 bottom-4 flex justify-center">
            {useButton}
          </div>
        ) : undefined
      }
    />
  );
}

type WorkflowTemplateCardProps = {
  template: IFlowTemplate;
  language: keyof IFlowTemplate['title'];
  onUse: (template: IFlowTemplate) => void;
};

export function WorkflowTemplateCard({
  template,
  language,
  onUse,
}: WorkflowTemplateCardProps) {
  const handleUse = useCallback(() => {
    onUse(template);
  }, [onUse, template]);

  return (
    <TemplateCard
      name={template.title[language]}
      description={template.description[language]}
      avatar={template.avatar}
      onUse={handleUse}
      layout={TemplateCardLayout.FooterAction}
    />
  );
}
