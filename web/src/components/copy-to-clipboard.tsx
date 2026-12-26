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

import { useTranslate } from '@/hooks/common-hooks';
import { cn } from '@/lib/utils';
import copy from 'copy-to-clipboard';
import { LucideCheck, LucideCopy } from 'lucide-react';
import { useState } from 'react';
import { Button, ButtonProps } from './ui/button';
import { Tooltip, TooltipContent, TooltipTrigger } from './ui/tooltip';

const CopyToClipboard = ({
  text,
  className,
  onClick,
  avoidButtonWrapper = false,
  ...buttonProps
}: {
  text: string | (() => string);
  avoidButtonWrapper?: boolean;
} & ButtonProps) => {
  const [copied, setCopied] = useState(false);
  const { t } = useTranslate('common');

  const handleCopy: ButtonProps['onClick'] = (event) => {
    onClick?.(event);
    if (event.defaultPrevented) return;
    const result = copy(typeof text === 'function' ? text() : text);
    setCopied(result);
    if (result) setTimeout(() => setCopied(false), 2000);
  };

  const icon = copied ? <LucideCheck /> : <LucideCopy />;
  const trigger = (
    <Button
      variant="transparent"
      size="icon-sm"
      {...buttonProps}
      onClick={handleCopy}
      className={cn(className, copied && '!text-state-success')}
    >
      {avoidButtonWrapper ? (
        <span aria-label={copied ? t('copied') : t('copy')}>{icon}</span>
      ) : (
        icon
      )}
    </Button>
  );

  return (
    <Tooltip open={copied ? true : undefined}>
      <TooltipTrigger asChild>{trigger}</TooltipTrigger>
      <TooltipContent>{copied ? t('copied') : t('copy')}</TooltipContent>
    </Tooltip>
  );
};

export default CopyToClipboard;

export function CopyToClipboardWithText({ text }: { text: string }) {
  return (
    <div className="bg-bg-card p-1 rounded-md flex gap-2">
      <span className="flex-1 truncate">{text}</span>
      <CopyToClipboard text={text}></CopyToClipboard>
    </div>
  );
}
