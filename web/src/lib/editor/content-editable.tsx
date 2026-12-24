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

/**
 * ContentEditable wrapper — thin wrapper around Lexical's contenteditable.
 */

import { ContentEditable } from '@lexical/react/LexicalContentEditable';
import type { JSX } from 'react';

interface Props {
  className?: string;
  placeholderClassName?: string;
  placeholder: string;
}

export default function LexicalContentEditable({
  className,
  placeholder,
  placeholderClassName,
}: Props): JSX.Element {
  return (
    <ContentEditable
      className={className ?? 'nim-content-editable'}
      aria-placeholder={placeholder}
      placeholder={
        <div className={placeholderClassName ?? 'nim-placeholder'}>
          {placeholder}
        </div>
      }
    />
  );
}
