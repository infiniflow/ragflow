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

import { render, screen, waitFor } from '@testing-library/react';

// Local type alias (not an imported binding) keeps the Tooltip mock typed
// without tripping the babel mock-hoisting transformer, which cannot rewrite
// an imported binding used in a type annotation.
type TooltipProps = { children: unknown };

const mockFetchDict = jest.fn<Record<string, string>, []>(() => ({}));
const mockSetDefaultModel = jest.fn<Promise<unknown>, [Record<string, string>]>(
  async () => ({}),
);

jest.mock('@/hooks/common-hooks', () => ({
  useTranslate: () => ({ t: (key: string) => key }),
}));

jest.mock('@/hooks/use-llm-request', () => ({
  // Keep the model-list hook available so the real model-tree-select module can
  // be loaded through requireActual below without booting the app shell.
  useFetchAllAddedModels: () => ({
    data: [],
    isFetched: true,
    isError: false,
    loading: false,
  }),
  useFetchDefaultModelDictionary: () => mockFetchDict(),
  useSetDefaultModel: () => ({
    setDefaultModel: mockSetDefaultModel,
    loading: false,
  }),
}));

jest.mock('@/components/model-tree-select', () => {
  const actual = jest.requireActual('@/components/model-tree-select');
  const spy = jest.fn(() => null);
  return {
    ...actual,
    ModelTreeSelect: spy,
    __selectSpy: spy,
  };
});

jest.mock('@/components/ui/tooltip', () => ({
  Tooltip: ({ children }: TooltipProps) => <>{children}</>,
  TooltipContent: ({ children }: TooltipProps) => <>{children}</>,
  TooltipTrigger: ({ children }: TooltipProps) => <>{children}</>,
}));

// eslint-disable-next-line import/first
import * as ModelTreeSelectModule from '@/components/model-tree-select';
// eslint-disable-next-line import/first
import { getDefaultModelIdByField } from '@/utils/llm-util';
// eslint-disable-next-line import/first
import SystemSetting from './system-setting';

const selectSpy = (
  ModelTreeSelectModule as unknown as {
    __selectSpy: jest.Mock;
  }
).__selectSpy;

const OCR_FIXTURE = {
  model_id: 'ocr-uuid-1',
  enable: true,
  model_instance: 'default',
  model_name: 'PaddleOCR',
  model_provider: 'PaddleOCR',
  model_type: 'ocr',
};

function ocrRowProps() {
  const call = selectSpy.mock.calls.find(
    ([props]: [{ modelTypes?: string[] }]) => props.modelTypes?.includes('ocr'),
  );
  return call?.[0] as
    | { modelTypes: string[]; value: string; onChange: (v: string) => void }
    | undefined;
}

beforeEach(() => {
  selectSpy.mockClear();
  mockSetDefaultModel.mockClear();
  const ocrValue = getDefaultModelIdByField([OCR_FIXTURE], 'ocr_id');
  mockFetchDict.mockReturnValue({
    llm_id: '',
    embd_id: '',
    scoring_id: '',
    img2txt_id: '',
    asr_id: '',
    rerank_id: '',
    tts_id: '',
    decision_id: '',
    ocr_id: ocrValue,
  });
});

describe('SystemSetting — OCR default model', () => {
  it('renders an OCR row bound to the ocr model type and value', () => {
    render(<SystemSetting />);

    expect(screen.getAllByText(/ocrModel/).length).toBeGreaterThan(0);
    const props = ocrRowProps();
    expect(props).toBeDefined();
    expect(props?.modelTypes).toEqual(['ocr']);
    // Cross-layer: the value rendered is exactly what the load path resolved
    // from the same OCR fixture.
    expect(props?.value).toBe(
      getDefaultModelIdByField([OCR_FIXTURE], 'ocr_id'),
    );
  });

  it('saves an OCR selection with model_type ocr', async () => {
    render(<SystemSetting />);
    const props = ocrRowProps();
    expect(props).toBeDefined();

    await props?.onChange('paddleocr@default@PaddleOCR');

    expect(mockSetDefaultModel).toHaveBeenCalledTimes(1);
    expect(mockSetDefaultModel).toHaveBeenCalledWith(
      expect.objectContaining({
        model_type: 'ocr',
        model_id: 'paddleocr@default@PaddleOCR',
      }),
    );
  });

  it('round-trips the OCR value from load into the save request', async () => {
    const loaded = getDefaultModelIdByField([OCR_FIXTURE], 'ocr_id');
    render(<SystemSetting />);
    const props = ocrRowProps();

    await waitFor(() => expect(props?.value).toBe(loaded));
    await props?.onChange(loaded);

    const saved = mockSetDefaultModel.mock.calls[0][0] as Record<
      string,
      string
    >;
    expect(saved.model_type).toBe('ocr');
    // 'ocr-uuid-1' has no '@', so parseModelValue returns null and the value
    // is persisted as a model_id — exactly what the load path resolved.
    expect(saved.model_id).toBe(loaded);
  });

  it('does not render an OCR row with a non-OCR model type', () => {
    render(<SystemSetting />);
    const ocrProps = ocrRowProps();
    expect(ocrProps?.modelTypes).not.toContain('chat');
    expect(ocrProps?.modelTypes).not.toContain('vlm');
  });
});
