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

// The real editor is a Lexical instance that needs the canvas store and the
// variable picker. A plain input keeps a test on the form's own wiring. Import
// this module before the form under test.
jest.mock('./components/prompt-editor', () => {
  const { forwardRef }: typeof import('react') = require('react');
  return {
    PromptEditor: forwardRef<
      HTMLInputElement,
      {
        value?: string;
        onChange?: (value?: string) => void;
        'aria-labelledby'?: string;
      }
    >(function PromptEditor({ value, onChange, ...props }, ref) {
      function handleChange(event: React.ChangeEvent<HTMLInputElement>) {
        onChange?.(event.target.value);
      }
      return (
        <input
          ref={ref}
          aria-labelledby={props['aria-labelledby']}
          value={value ?? ''}
          onChange={handleChange}
        />
      );
    }),
  };
});

export {};
