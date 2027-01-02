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

import { CodeHighlightNode, CodeNode } from '@lexical/code';
import {
  InitialConfigType,
  LexicalComposer,
} from '@lexical/react/LexicalComposer';
import { ContentEditable } from '@lexical/react/LexicalContentEditable';
import { LexicalErrorBoundary } from '@lexical/react/LexicalErrorBoundary';
import { RichTextPlugin } from '@lexical/react/LexicalRichTextPlugin';
import { HeadingNode, QuoteNode } from '@lexical/rich-text';
import { $getRoot, EditorState, Klass, LexicalNode } from 'lexical';

import { Switch } from '@/components/ui/switch';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip';
import { cn } from '@/lib/utils';
import { JsonSchemaDataType } from '@/pages/agent/constant';
import { useLexicalComposerContext } from '@lexical/react/LexicalComposerContext';
import { Variable } from 'lucide-react';
import {
  forwardRef,
  ReactNode,
  useCallback,
  useEffect,
  useId,
  useMemo,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';
import { EnterKeyPlugin } from './enter-key-plugin';
import { insertVariableTrigger } from './insert-variable-trigger';
import { PasteHandlerPlugin } from './paste-handler-plugin';
import theme from './theme';
import { VariableNode } from './variable-node';
import { VariableOnChangePlugin } from './variable-on-change-plugin';
import VariablePickerMenuPlugin, {
  VariablePickerMenuPluginProps,
} from './variable-picker-plugin';

// Catch any errors that occur during Lexical updates and log them
// or throw them as needed. If you don't throw them, Lexical will
// try to recover gracefully without losing user data.
function onError(error: Error) {
  console.error(error);
}

const Nodes: Array<Klass<LexicalNode>> = [
  HeadingNode,
  QuoteNode,
  CodeHighlightNode,
  CodeNode,
  VariableNode,
];

type EditableAttributes = Pick<
  React.ComponentProps<typeof ContentEditable>,
  | 'id'
  | 'aria-label'
  | 'aria-labelledby'
  | 'aria-describedby'
  | 'aria-invalid'
  | 'aria-required'
>;

type PromptContentProps = {
  enablePathQueryAutoMerge: boolean;
  showToolbar?: boolean;
  showMergePath?: boolean;
  multiLine?: boolean;
  onBlur?: () => void;
  onEnablePathQueryAutoMergeChange: (checked: boolean) => void;
} & EditableAttributes;

type IProps = {
  enablePathQueryAutoMerge?: boolean;
  showToolbar?: boolean;
  showMergePath?: boolean;
  multiLine?: boolean;
  value?: string;
  onChange?: (value?: string) => void;
  onBlur?: () => void;
  placeholder?: ReactNode;
  types?: JsonSchemaDataType[];
} & Pick<VariablePickerMenuPluginProps, 'extraOptions' | 'baseOptions'> &
  EditableAttributes;

function PromptContent({
  enablePathQueryAutoMerge,
  showToolbar = true,
  showMergePath = true,
  multiLine = true,
  onBlur,
  onEnablePathQueryAutoMergeChange,
  ...editableAttributes
}: PromptContentProps) {
  const [editor] = useLexicalComposerContext();
  const [isBlur, setIsBlur] = useState(false);
  const { t } = useTranslation();

  const handleVariableIconClick = useCallback(() => {
    insertVariableTrigger(editor);
  }, [editor]);

  const handleBlur = useCallback(() => {
    setIsBlur(true);
    onBlur?.();
  }, [onBlur]);

  const handleFocus = useCallback(() => {
    setIsBlur(false);
  }, []);

  return (
    <section
      className={cn('border rounded-sm ', { 'border-accent-primary': !isBlur })}
    >
      {showToolbar && (
        <div className="border-b px-2 py-2 justify-end flex items-center gap-2">
          <Tooltip>
            <TooltipTrigger asChild>
              <span className="inline-block cursor-pointer cursor p-0.5 hover:bg-gray-100 dark:hover:bg-slate-800 rounded-sm">
                <Variable size={16} onClick={handleVariableIconClick} />
              </span>
            </TooltipTrigger>
            <TooltipContent>
              <p>{t('flow.insertVariableTip')}</p>
            </TooltipContent>
          </Tooltip>
          {showMergePath && (
            <Tooltip>
              <TooltipTrigger asChild>
                <label className="flex cursor-pointer items-center rounded-sm border border-border bg-bg-base/95 px-1 py-0.5 shadow-sm backdrop-blur-sm">
                  <span className="sr-only">{t('flow.mergePath')}</span>
                  <div className="origin-right scale-75">
                    <Switch
                      checked={enablePathQueryAutoMerge}
                      onCheckedChange={onEnablePathQueryAutoMergeChange}
                      aria-label={t('flow.mergePath')}
                    />
                  </div>
                </label>
              </TooltipTrigger>
              <TooltipContent>
                <p>{t('flow.mergePath')}</p>
                <p>{t('flow.mergePathTip')}</p>
              </TooltipContent>
            </Tooltip>
          )}
        </div>
      )}
      <div className="relative">
        {!showToolbar && showMergePath && (
          <div className="absolute inset-y-0 right-2 z-10 flex items-center">
            <Tooltip>
              <TooltipTrigger asChild>
                <label className="flex cursor-pointer items-center rounded-sm px-1 py-0.5 shadow-sm backdrop-blur-sm">
                  <span className="sr-only">{t('flow.mergePath')}</span>
                  <div className="origin-right scale-75">
                    <Switch
                      checked={enablePathQueryAutoMerge}
                      onCheckedChange={onEnablePathQueryAutoMergeChange}
                      aria-label={t('flow.mergePath')}
                    />
                  </div>
                </label>
              </TooltipTrigger>
              <TooltipContent>
                <p>{t('flow.mergePath')}</p>
                <p>{t('flow.mergePathTip')}</p>
              </TooltipContent>
            </Tooltip>
          </div>
        )}
        <ContentEditable
          {...editableAttributes}
          className={cn(
            'relative px-2 py-1 focus-visible:outline-none max-h-[50vh] overflow-auto text-sm',
            {
              'pr-14': !showToolbar && showMergePath,
              'min-h-40': multiLine,
            },
          )}
          onBlur={handleBlur}
          onFocus={handleFocus}
        />
      </div>
    </section>
  );
}

export const PromptEditor = forwardRef(function PromptEditor(
  {
    value,
    onChange,
    onBlur,
    placeholder,
    showToolbar = true,
    showMergePath = true,
    multiLine = true,
    enablePathQueryAutoMerge = true,
    extraOptions,
    baseOptions,
    types,
    ...editableAttributes
  }: IProps,
  ref: React.Ref<HTMLDivElement>,
) {
  const { t } = useTranslation();
  const id = useId();
  const [isPathQueryAutoMergeEnabled, setIsPathQueryAutoMergeEnabled] =
    useState(enablePathQueryAutoMerge);
  const initialConfig: InitialConfigType = useMemo(
    () => ({
      namespace: `PromptEditor-${id}`,
      theme,
      onError,
      nodes: Nodes,
    }),
    [id],
  );

  useEffect(() => {
    setIsPathQueryAutoMergeEnabled(enablePathQueryAutoMerge);
  }, [enablePathQueryAutoMerge]);

  const onValueChange = useCallback(
    (editorState: EditorState) => {
      editorState?.read(() => {
        const text = $getRoot().getTextContent();
        onChange?.(text);
      });
    },
    [onChange],
  );

  return (
    <div ref={ref} className="relative">
      <LexicalComposer initialConfig={initialConfig}>
        <RichTextPlugin
          contentEditable={
            <PromptContent
              {...editableAttributes}
              enablePathQueryAutoMerge={isPathQueryAutoMergeEnabled}
              showToolbar={showToolbar}
              showMergePath={showMergePath}
              multiLine={multiLine}
              onBlur={onBlur}
              onEnablePathQueryAutoMergeChange={setIsPathQueryAutoMergeEnabled}
            ></PromptContent>
          }
          placeholder={
            <div
              className={cn(
                '-z-10 absolute top-1 left-2 text-text-disabled pointer-events-none',
                {
                  'truncate max-w-[calc(100%-4rem)]': !multiLine,
                  'top-12': showToolbar,
                },
              )}
            >
              {placeholder || t('common.promptPlaceholder')}
            </div>
          }
          ErrorBoundary={LexicalErrorBoundary}
        />
        <VariablePickerMenuPlugin
          value={value}
          extraOptions={extraOptions}
          baseOptions={baseOptions}
          types={types}
        ></VariablePickerMenuPlugin>
        <PasteHandlerPlugin />
        <EnterKeyPlugin />
        <VariableOnChangePlugin
          enablePathQueryAutoMerge={isPathQueryAutoMergeEnabled}
          onChange={onValueChange}
        ></VariableOnChangePlugin>
      </LexicalComposer>
    </div>
  );
});
