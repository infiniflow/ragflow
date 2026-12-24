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

import { cn } from '@/lib/utils';
import DOMPurify from 'dompurify';
import { useMemo } from 'react';

type SandboxedHtmlProps = {
  html: string;
  title: string;
  className?: string;
};

export function SandboxedHtml({ html, title, className }: SandboxedHtmlProps) {
  const sanitizedHtml = useMemo(
    () =>
      DOMPurify.sanitize(html, {
        WHOLE_DOCUMENT: true,
        SANITIZE_NAMED_PROPS: true,
      }),
    [html],
  );

  return (
    <iframe
      title={title}
      sandbox=""
      referrerPolicy="no-referrer"
      srcDoc={sanitizedHtml}
      className={cn(
        'block h-full min-h-64 w-full border-0 bg-background-paper',
        className,
      )}
    />
  );
}
