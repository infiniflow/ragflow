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

// Shared harness for node and tool form tests. Import it before the form under
// test, because it installs Jest mocks. Like form-test-mocks, it lives outside
// __tests__/ so that Jest does not take it for a test suite.
import { installResizeObserverStub } from './form-test-mocks';
import { TooltipProvider } from '@/components/ui/tooltip';
import { act, render, screen } from '@testing-library/react';

let mockForm: any;
let mockToolValues: Record<string, any> = {};

// The real hooks read from and write to the canvas store. Capture the form
// instead, so that a test can read the values it would save.
jest.mock('../hooks/use-watch-form-change', () => ({
  useWatchFormChange: (_id: string | undefined, form: any) => {
    mockForm = form;
  },
}));
jest.mock('./tool-form/use-watch-change', () => ({
  useWatchFormChange: (form: any) => {
    mockForm = form;
  },
}));
jest.mock('./tool-form/use-values', () => ({
  useValues: () => mockToolValues,
}));
// The variable menu needs the canvas store and is not under test.
jest.mock('./components/prompt-editor/variable-picker-plugin', () => ({
  __esModule: true,
  default: () => null,
}));

beforeAll(installResizeObserverStub);

beforeEach(() => {
  mockForm = undefined;
});

/** The form that was rendered last. */
export function currentForm() {
  return mockForm;
}

export function renderNodeForm(
  NodeForm: React.ComponentType<any>,
  form: Record<string, any> = {},
) {
  return render(
    <TooltipProvider>
      <NodeForm node={{ id: 'Node:0', data: { form } }} />
    </TooltipProvider>,
  );
}

export function renderToolForm(
  ToolForm: React.ComponentType,
  values: Record<string, any>,
) {
  mockToolValues = values;
  return render(
    <TooltipProvider>
      <ToolForm />
    </TooltipProvider>,
  );
}

/** Submits the form and returns the save callback it was given. */
export async function submitForm() {
  const save = jest.fn();
  await act(async () => {
    await mockForm.handleSubmit(save)();
  });
  return save;
}

/** Checks the label and the validation message of the real URL editor. */
export async function expectAccessibleUrlEditor(
  NodeForm: React.ComponentType<any>,
  label: string,
) {
  const { container } = renderNodeForm(NodeForm);
  const editor = container.querySelector('[contenteditable="true"]');
  expect(editor).toHaveAccessibleName(label);
  expect(editor).toHaveAttribute(
    'id',
    screen.getByText(label).closest('label')?.htmlFor,
  );
  expect(editor).toHaveAttribute('aria-required', 'true');
  expect(screen.getByText(label).closest('label')).toHaveClass(
    'before:content-["*"]',
  );
  expect(editor).toHaveAttribute('aria-invalid', 'false');

  await act(async () => {
    mockForm.setError('url', { message: 'URL required' });
  });
  expect(editor).toHaveAttribute('aria-invalid', 'true');
  expect(editor?.getAttribute('aria-describedby')?.split(' ')).toContain(
    screen.getByText('URL required').id,
  );
}
