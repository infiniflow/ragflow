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

import { render, screen } from '@testing-library/react';
import ParserForm from '.';

jest.mock('react-i18next', () => ({
  ...jest.requireActual('react-i18next'),
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/hooks/use-llm-request', () => ({
  useFetchDefaultModelDictionary: () => ({}),
}));

jest.mock('../../hooks/use-form-values', () => ({
  useFormValues: (_defaults: unknown, node: any) => node?.data?.form ?? {},
}));

jest.mock('../../hooks/use-watch-form-change', () => ({
  useWatchFormChange: () => {},
}));

jest.mock('../../hooks/use-form-change-callback', () => ({
  useFormChangeCallback: () => {},
}));

jest.mock(
  '@/components/pipeline-operator-tabs/use-sync-external-form-errors',
  () => ({
    useSyncExternalFormErrors: () => {},
  }),
);

jest.mock('@/ee/components/parser-extension-fields', () => ({
  ParserExtensionFields: () => <span>extension fields</span>,
}));

jest.mock('./vision-form-fields', () => ({
  VisionEnhancementFormFields: () => <span>vision fields</span>,
}));

const node = {
  id: 'Parser:parse',
  data: {
    form: {
      enable_vision_enhancement: true,
      vlm: { llm_id: '', system_prompt: '', lang: '' },
      setups: [{ fileFormat: 'json' }],
    },
  },
} as any;

describe('ParserForm visionOnly', () => {
  it('renders only the global vision fields', () => {
    render(<ParserForm node={node} visionOnly />);

    expect(screen.getByText('vision fields')).toBeInTheDocument();
    expect(screen.queryByText('extension fields')).not.toBeInTheDocument();
    expect(
      screen.queryByText('flow.fileFormatOptions.json'),
    ).not.toBeInTheDocument();
  });

  it('renders the file setups when not visionOnly', () => {
    render(<ParserForm node={node} />);

    expect(screen.getByText('vision fields')).toBeInTheDocument();
    expect(screen.getByText('extension fields')).toBeInTheDocument();
    expect(screen.getByText('flow.fileFormatOptions.json')).toBeInTheDocument();
  });
});
