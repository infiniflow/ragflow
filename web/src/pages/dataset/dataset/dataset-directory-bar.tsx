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

import { Button } from '@/components/ui/button';
import { ChevronRight, House } from 'lucide-react';
import { useTranslation } from 'react-i18next';

export interface ISourceFolder {
  name: string;
  path: string;
  total: number;
}

interface DatasetDirectoryBarProps {
  parentPath: string;
  onChange: (path: string) => void;
}

// A zero-copy source keeps its own folder structure; the dataset page browses
// that structure instead of showing one flat list of paths.
export function DatasetDirectoryBar({
  parentPath,
  onChange,
}: DatasetDirectoryBarProps) {
  const { t } = useTranslation();
  const segments = parentPath ? parentPath.split('/') : [];

  // Nothing to show at the source root: the root's folders are the table's
  // first rows, exactly like the file manager.
  if (segments.length === 0) {
    return null;
  }

  return (
    <div className="flex flex-col gap-2 py-2">
      <div className="flex items-center gap-1 text-sm text-text-secondary">
        <Button variant="ghost" size="sm" onClick={() => onChange('')}>
          <House className="size-4" />
          {t('knowledgeDetails.sourceRoot')}
        </Button>
        {segments.map((segment, index) => {
          const path = segments.slice(0, index + 1).join('/');
          return (
            <span key={path} className="flex items-center gap-1">
              <ChevronRight className="size-4" />
              <Button
                variant="ghost"
                size="sm"
                onClick={() => onChange(path)}
                className={
                  index === segments.length - 1 ? 'font-medium' : undefined
                }
              >
                {segment}
              </Button>
            </span>
          );
        })}
      </div>
    </div>
  );
}
