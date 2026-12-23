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

import {
  $createParagraphNode,
  $createTextNode,
  $getRoot,
  createEditor,
  LexicalEditor,
} from 'lexical';
import { insertVariableTrigger } from '../insert-variable-trigger';

describe('insertVariableTrigger', () => {
  let editor: LexicalEditor;
  let rootElement: HTMLDivElement;

  beforeEach(() => {
    editor = createEditor({
      namespace: 'insert-variable-trigger-test',
      onError: (error) => {
        throw error;
      },
    });
    rootElement = document.createElement('div');
    document.body.appendChild(rootElement);
    editor.setRootElement(rootElement);
  });

  afterEach(() => {
    editor.setRootElement(null);
    rootElement.remove();
  });

  it('inserts the variable menu trigger without leading whitespace when the editor has never been focused', () => {
    insertVariableTrigger(editor);

    editor.getEditorState().read(() => {
      expect($getRoot().getTextContent()).toBe('/');
    });
  });

  it('inserts the variable menu trigger without leading whitespace at an existing caret in an empty editor', () => {
    editor.update(
      () => {
        const paragraph = $createParagraphNode();
        $getRoot().append(paragraph);
        paragraph.selectStart();
      },
      { discrete: true },
    );

    insertVariableTrigger(editor);

    editor.getEditorState().read(() => {
      expect($getRoot().getTextContent()).toBe('/');
    });
  });

  it('inserts the variable menu trigger at the existing caret', () => {
    editor.update(
      () => {
        const text = $createTextNode('hello');
        $getRoot().append($createParagraphNode().append(text));
        text.select(2, 2);
      },
      { discrete: true },
    );

    insertVariableTrigger(editor);

    editor.getEditorState().read(() => {
      expect($getRoot().getTextContent()).toBe('he /llo');
    });
  });
});
