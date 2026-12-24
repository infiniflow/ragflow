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

import { fireEvent, render, screen } from '@testing-library/react';
import {
  SAVED_CREDENTIAL_MASK,
  SavedCredentialInput,
} from './saved-credential-input';

describe('SavedCredentialInput', () => {
  it('keeps the saved credential mask selected on mouse release', () => {
    render(
      <SavedCredentialInput
        aria-label="API key"
        value={SAVED_CREDENTIAL_MASK}
        maskedValue="sk-a**********z9"
      />,
    );

    const input = screen.getByLabelText('API key') as HTMLInputElement;
    const mouseUp = new MouseEvent('mouseup', {
      bubbles: true,
      cancelable: true,
    });
    fireEvent(input, mouseUp);

    expect(mouseUp.defaultPrevented).toBe(true);
    expect(input.selectionStart).toBe(0);
    expect(input.selectionEnd).toBe(input.value.length);
  });
});
