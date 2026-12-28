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
import {
  $createLineBreakNode,
  $createTextNode,
  $getSelection,
  $isRangeSelection,
  LexicalNode,
  PASTE_COMMAND,
} from 'lexical';
import { useEffect } from 'react';

function PasteHandlerPlugin() {
  const [editor] = useLexicalComposerContext();

  useEffect(() => {
    const removeListener = editor.registerCommand(
      PASTE_COMMAND,
      (clipboardEvent: ClipboardEvent) => {
        const clipboardData = clipboardEvent.clipboardData;
        if (!clipboardData) {
          return false;
        }

        const text = clipboardData.getData('text/plain');
        if (!text) {
          return false;
        }

        // Handle text with line breaks
        if (text.includes('\n')) {
          editor.update(() => {
            const selection = $getSelection();
            if (selection && $isRangeSelection(selection)) {
              // Build an array of nodes (TextNodes and LineBreakNodes).
              // Insert nodes directly into selection to avoid creating
              // extra paragraph boundaries which cause newline multiplication.
              const nodes: LexicalNode[] = [];
              const lines = text.split('\n');

              lines.forEach((lineText, index) => {
                if (lineText) {
                  nodes.push($createTextNode(lineText));
                }

                // Add LineBreakNode between lines (not after the last line)
                if (index < lines.length - 1) {
                  nodes.push($createLineBreakNode());
                }
              });

              selection.insertNodes(nodes);
            }
          });

          // Prevent default paste behavior
          clipboardEvent.preventDefault();
          return true;
        }

        // If no line breaks, use default behavior
        return false;
      },
      4,
    );

    return () => {
      removeListener();
    };
  }, [editor]);

  return null;
}

export { PasteHandlerPlugin };
