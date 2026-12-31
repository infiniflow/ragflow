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
import Editor from '@monaco-editor/react';
import { Minimize2 } from 'lucide-react';
import { CodeEditorOptions } from './monaco-config';

interface ExpandedEditorProps {
  visible: boolean;
  onClose: () => void;
  theme: string;
  language: string;
  value: string;
  onChange: (value: string) => void;
}

export function ExpandedEditor({
  visible,
  onClose,
  theme,
  language,
  value,
  onChange,
}: ExpandedEditorProps) {
  if (!visible) return null;

  return (
    <div className="absolute inset-0 z-10 flex flex-col bg-bg-base">
      <div className="flex items-center justify-between border-b px-5 py-3">
        <span className="font-medium">Code</span>
        <Button variant="ghost" onClick={onClose} type="button">
          <Minimize2 className="size-4" />
        </Button>
      </div>
      <div className="min-h-0 flex-1 p-4">
        <Editor
          height="100%"
          theme={theme}
          language={language}
          options={CodeEditorOptions}
          value={value}
          onChange={(val) => {
            onChange(val ?? '');
          }}
        />
      </div>
    </div>
  );
}
