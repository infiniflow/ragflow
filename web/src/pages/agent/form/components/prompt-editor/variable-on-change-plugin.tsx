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

import { useLexicalComposerContext } from '@lexical/react/LexicalComposerContext';
import { EditorState, LexicalEditor, TextNode } from 'lexical';
import { useEffect } from 'react';
import { ProgrammaticTag } from './constant';
import { mergeLeadingVariablePathTextNode } from './variable-path-transform';

interface VariableOnChangePluginProps {
  enablePathQueryAutoMerge?: boolean;
  onChange: (
    editorState: EditorState,
    editor?: LexicalEditor,
    tags?: Set<string>,
  ) => void;
}

export function VariableOnChangePlugin({
  enablePathQueryAutoMerge = true,
  onChange,
}: VariableOnChangePluginProps) {
  // Access the editor through the LexicalComposerContext
  const [editor] = useLexicalComposerContext();
  // Wrap our listener in useEffect to handle the teardown and avoid stale references.
  useEffect(() => {
    const removeTransform = enablePathQueryAutoMerge
      ? editor.registerNodeTransform(TextNode, mergeLeadingVariablePathTextNode)
      : () => {};
    const removeUpdateListener = editor.registerUpdateListener(
      ({ editorState, tags, dirtyElements }) => {
        // Check if there is a "programmatic" tag
        const isProgrammaticUpdate = tags.has(ProgrammaticTag);

        // The onchange event is only triggered when the data is manually updated
        // Otherwise, the content will be displayed incorrectly.
        if (dirtyElements.size > 0 && !isProgrammaticUpdate) {
          onChange(editorState);
        }
      },
    );

    return () => {
      removeTransform();
      removeUpdateListener();
    };
  }, [editor, enablePathQueryAutoMerge, onChange]);

  return null;
}
