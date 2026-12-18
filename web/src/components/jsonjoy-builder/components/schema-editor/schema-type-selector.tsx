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

import type { FC } from 'react';
import { useTranslation } from '../../hooks/use-translation';
import type { Translation } from '../../i18n/translation-keys';
import { cn } from '../../lib/utils';
import type { SchemaType } from '../../types/json-schema';

interface SchemaTypeSelectorProps {
  id?: string;
  value: SchemaType;
  onChange: (value: SchemaType) => void;
}

interface TypeOption {
  id: SchemaType;
  label: keyof Translation;
  description: keyof Translation;
}

const typeOptions: TypeOption[] = [
  {
    id: 'string',
    label: 'fieldTypeTextLabel',
    description: 'fieldTypeTextDescription',
  },
  {
    id: 'number',
    label: 'fieldTypeNumberLabel',
    description: 'fieldTypeNumberDescription',
  },
  {
    id: 'boolean',
    label: 'fieldTypeBooleanLabel',
    description: 'fieldTypeBooleanDescription',
  },
  {
    id: 'object',
    label: 'fieldTypeObjectLabel',
    description: 'fieldTypeObjectDescription',
  },
  {
    id: 'array',
    label: 'fieldTypeArrayLabel',
    description: 'fieldTypeArrayDescription',
  },
];

const SchemaTypeSelector: FC<SchemaTypeSelectorProps> = ({
  id,
  value,
  onChange,
}) => {
  const t = useTranslation();
  return (
    <div
      id={id}
      className="grid grid-cols-1 xs:grid-cols-2 md:grid-cols-3 gap-2"
    >
      {typeOptions.map((type) => (
        <button
          type="button"
          key={type.id}
          title={t[type.description]}
          className={cn(
            'p-2.5 rounded-lg border-2 text-left transition-all duration-200',
            value === type.id
              ? 'border-primary bg-primary/5 shadow-xs'
              : 'border-border hover:border-primary/30 hover:bg-border-button',
          )}
          onClick={() => onChange(type.id)}
        >
          <div className="font-medium text-sm">{t[type.label]}</div>
          <div className="text-xs text-muted-foreground line-clamp-1">
            {t[type.description]}
          </div>
        </button>
      ))}
    </div>
  );
};

export default SchemaTypeSelector;
