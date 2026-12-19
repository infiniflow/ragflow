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

import request from '@/utils/request';
import { fireEvent, render, screen } from '@testing-library/react';
import { ImagePreviewer } from './image-preview';

jest.mock('@/utils/request', () => ({ __esModule: true, default: jest.fn() }));
jest.mock('@/utils/authorization-util', () => ({
  getAuthorization: () => 'test-token',
}));
jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { error: jest.fn() },
}));

describe('ImagePreviewer', () => {
  it('keeps the image URL usable after load and releases it on unmount', async () => {
    const objectUrl = 'blob:https://ragflow.example/preview';
    const createObjectURL = jest.fn(() => objectUrl);
    const revokeObjectURL = jest.fn();
    Object.assign(URL, { createObjectURL, revokeObjectURL });
    const image = new Blob(['image'], { type: 'image/png' });
    jest.mocked(request).mockResolvedValueOnce({ data: image });

    const { unmount } = render(
      <ImagePreviewer url="/documents/image/preview" />,
    );
    const preview = await screen.findByRole('img');
    expect(preview).toHaveAttribute('src', objectUrl);
    expect(createObjectURL).toHaveBeenCalledWith(image);

    fireEvent.load(preview);
    expect(revokeObjectURL).not.toHaveBeenCalled();

    unmount();
    expect(revokeObjectURL).toHaveBeenCalledTimes(1);
    expect(revokeObjectURL).toHaveBeenCalledWith(objectUrl);
  });
});
