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

import { useIsDarkTheme } from '@/components/theme-provider';
import { decodeAngleBracketEntities } from '@/utils/chat';
import classNames from 'classnames';
import {
  createContext,
  memo,
  useContext,
  type ComponentPropsWithoutRef,
} from 'react';
import type { ExtraProps } from 'react-markdown';
import SyntaxHighlighter from 'react-syntax-highlighter';
import atomOneDark from 'react-syntax-highlighter/dist/cjs/styles/hljs/atom-one-dark';
import docco from 'react-syntax-highlighter/dist/cjs/styles/hljs/docco';

export const MarkdownStreaming = createContext(false);

const supportedLanguages = new Set(SyntaxHighlighter.supportedLanguages);
const aliases: Readonly<Record<string, string>> = {
  py: 'python',
  sh: 'bash',
  shell: 'bash',
  zsh: 'bash',
  js: 'javascript',
  jsx: 'javascript',
  ts: 'typescript',
  tsx: 'typescript',
  md: 'markdown',
  yml: 'yaml',
  html: 'xml',
  svg: 'xml',
  'c++': 'cpp',
  'c#': 'csharp',
};
const plainLanguages = new Set([
  'csv',
  'tsv',
  'text',
  'txt',
  'plaintext',
  'jsonl',
  'log',
]);
const maxHighlightLength = 8_192;
const maxHighlightLines = 200;

const InsideCodeBlock = createContext(false);
const blockCodeClassName = 'block whitespace-pre-wrap [overflow-wrap:anywhere]';
const blockCodeStyle = {
  fontFamily: 'inherit',
  fontSize: 'inherit',
  lineHeight: 'inherit',
  color: 'inherit',
  whiteSpace: 'pre-wrap',
  overflowWrap: 'anywhere',
} as const;

export function MarkdownPre({
  node,
  className,
  children,
  ...props
}: ComponentPropsWithoutRef<'pre'> & ExtraProps) {
  void node;
  return (
    <pre
      {...props}
      className={classNames(
        className,
        'overflow-x-auto rounded-md bg-bg-card p-2 font-mono text-text-primary',
      )}
    >
      <InsideCodeBlock.Provider value>{children}</InsideCodeBlock.Provider>
    </pre>
  );
}

const HighlightedCode = memo(function HighlightedCode({
  code,
  language,
}: {
  code: string;
  language: string;
}) {
  const dark = useIsDarkTheme();
  return (
    <SyntaxHighlighter
      PreTag="span"
      language={language}
      style={dark ? atomOneDark : docco}
      customStyle={{ display: 'contents', color: 'inherit' }}
      codeTagProps={{ className: blockCodeClassName, style: blockCodeStyle }}
    >
      {code}
    </SyntaxHighlighter>
  );
});

export function MarkdownCode({
  children,
  className,
  node,
  inlineClassName,
  ...props
}: ComponentPropsWithoutRef<'code'> &
  ExtraProps & { inlineClassName?: string }) {
  void node;
  const streaming = useContext(MarkdownStreaming);
  const insideCodeBlock = useContext(InsideCodeBlock);
  const requestedLanguage = /(?:^|\s)language-([^\s]+)/
    .exec(className ?? '')?.[1]
    ?.toLowerCase();
  const block = insideCodeBlock || Boolean(requestedLanguage);
  const code =
    typeof children === 'string'
      ? decodeAngleBracketEntities(
          block ? children.replace(/\n$/, '') : children,
        )
      : children;
  const language = requestedLanguage
    ? Object.hasOwn(aliases, requestedLanguage)
      ? aliases[requestedLanguage]
      : requestedLanguage
    : undefined;
  if (
    language &&
    !streaming &&
    !plainLanguages.has(language) &&
    supportedLanguages.has(language) &&
    typeof code === 'string' &&
    code.length <= maxHighlightLength &&
    code.split('\n').length <= maxHighlightLines
  ) {
    return <HighlightedCode code={code} language={language} />;
  }
  return (
    <code
      {...props}
      style={block ? { ...props.style, ...blockCodeStyle } : props.style}
      className={classNames(
        className,
        block ? blockCodeClassName : 'text-wrap break-words',
        !block && inlineClassName,
      )}
    >
      {code}
    </code>
  );
}
