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

import { Badge } from '@/components/ui/badge';
import { Card, CardContent } from '@/components/ui/card';
import { ICompilationTemplateOutputField } from '@/interfaces/database/compilation-template';
import { useFormContext, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';

type SectionOutputFieldsProps = {
  sectionPath: string;
};

// The section's output_fields are what the compiler renders into the response
// skeleton, so they are part of the compiled row and have to be visible here.
// They are read from the template, not authored per group: the value rides
// along untouched and is edited in the template itself.
export function SectionOutputFields({ sectionPath }: SectionOutputFieldsProps) {
  const { t } = useTranslation();
  const form = useFormContext();

  const outputFields = useWatch({
    control: form.control,
    name: `${sectionPath}.output_fields`,
  }) as ICompilationTemplateOutputField[] | undefined;

  if (!outputFields?.length) return null;

  return (
    <Card className="mt-4">
      <CardContent className="flex flex-col gap-3 p-4">
        <div className="flex flex-col gap-1">
          <span className="text-sm font-medium">
            {t('knowledgeCompilation.outputFields')}
          </span>
          <span className="text-xs text-text-secondary">
            {t('knowledgeCompilation.outputFieldsTip')}
          </span>
        </div>

        <div className="flex flex-col gap-3">
          {outputFields.map((field, index) => (
            <div
              key={`${field.name ?? 'output-field'}-${index}`}
              className="flex flex-col gap-1"
            >
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-sm font-medium">{field.name}</span>
                {field.type && <Badge variant="secondary">{field.type}</Badge>}
                {field.required && (
                  <Badge variant="secondary">
                    {t('knowledgeCompilation.outputFieldRequired')}
                  </Badge>
                )}
              </div>
              {field.description && (
                <span className="text-xs text-text-secondary whitespace-pre-wrap">
                  {field.description}
                </span>
              )}
              {field.shape && (
                <code className="text-xs text-text-secondary break-all">
                  {field.shape}
                </code>
              )}
            </div>
          ))}
        </div>
      </CardContent>
    </Card>
  );
}
