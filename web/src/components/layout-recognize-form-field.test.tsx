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

import { act, fireEvent, render, screen } from '@testing-library/react';
import { useForm } from 'react-hook-form';
import { LayoutRecognizeFormField } from './layout-recognize-form-field';
import { useModelTree } from './model-tree-select';
import { Form } from './ui/form';
import { TooltipProvider } from './ui/tooltip';

jest.mock('@/hooks/common-hooks', () => ({
  useTranslate: () => ({ t: (key: string) => key }),
}));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, fallback?: string) => fallback ?? key,
  }),
}));

// The real hook module transitively boots the app shell (router), so the
// models query stays stubbed even though the component only sees useModelTree.
jest.mock('@/hooks/use-llm-request', () => ({
  useFetchAllAddedModels: jest.fn(() => ({
    data: [],
    isFetched: true,
    isError: false,
  })),
}));

jest.mock('./model-tree-select', () => ({
  buildModelTree: () => [],
  useModelTree: jest.fn(() => ({
    treeData: [],
    models: [],
    allAddedModels: [
      { model_id: 'mineru-uuid', provider_name: 'MinerU' },
      { model_id: 'minerunet-uuid', provider_name: 'MinerU.Net' },
      {
        model_id: 'xiaomi-uuid',
        provider_name: 'XiaomiOCR',
        name: 'SeerRay-Lab/Xiaomi-OCR-0',
        instance_name: 'default',
      },
      {
        model_id: 'ovis-uuid',
        provider_name: 'OvisOCR3',
        name: 'ATH-MaaS/OvisOCR3',
        instance_name: 'local',
      },
      { model_id: 'other-uuid', provider_name: 'Other' },
    ],
    isFetched: true,
    isError: false,
  })),
}));
const mockTreeProps: {
  current: {
    data?: unknown[];
    value?: unknown;
    onChange?: (value: string) => void;
  };
} = { current: {} };

jest.mock('./tree-select', () => {
  const React = jest.requireActual('react');
  return {
    TreeSelect: React.forwardRef(
      (
        props: {
          data?: unknown[];
          value?: unknown;
          onChange?: (value: string) => void;
        },
        ref: import('react').ForwardedRef<HTMLButtonElement>,
      ) => {
        mockTreeProps.current = props;
        return (
          <button type="button" ref={ref}>
            Parser selector
          </button>
        );
      },
    ),
  };
});
jest.mock('./paddleocr-options-form-field', () => ({
  PaddleOCROptionsFormField: () => null,
}));

// The opt-in prop is still being introduced; cast keeps the RED test compiling
// while the implementation catches up.
const AnyLayoutRecognizeFormField: any = LayoutRecognizeFormField;

/** Hosts real options in either the PDF setup or default parser form path. */
function Fixture({
  method,
  showOptions = true,
  defaultSelector = false,
  explicit = false,
  optionsWithoutLLM,
  layoutRecognizerField,
  layoutRecognizer = '',
}: {
  method?: string;
  showOptions?: boolean;
  defaultSelector?: boolean;
  explicit?: boolean;
  optionsWithoutLLM?: { value: string; label: string }[];
  layoutRecognizerField?: string;
  layoutRecognizer?: string;
}) {
  const options = explicit
    ? { mineru_formula_enable: false, mineru_table_enable: true }
    : {};
  const form = useForm({
    defaultValues: defaultSelector
      ? { parser_config: { layout_recognize: method, ...options } }
      : {
          setups: [
            {
              parse_method: method,
              layout_recognizer: layoutRecognizer,
              ...options,
            },
          ],
        },
  });
  const values = form.watch();

  return (
    <TooltipProvider>
      <Form {...form}>
        <AnyLayoutRecognizeFormField
          name={
            defaultSelector
              ? 'parser_config.layout_recognize'
              : 'setups.0.parse_method'
          }
          resourceTenantId="owner-tenant"
          showMineruOptions={showOptions}
          showPaddleocrOptions={false}
          optionsWithoutLLM={optionsWithoutLLM}
          layoutRecognizerField={layoutRecognizerField}
        />
        <output data-testid="form-values">{JSON.stringify(values)}</output>
      </Form>
    </TooltipProvider>
  );
}

describe('MinerU PDF options', () => {
  it.each([
    'mineru-uuid',
    'minerunet-uuid',
    'model@instance@MinerU',
    'model@MinerU.Net',
    'mineru',
  ])('recognizes %s without relying on the model name', (method) => {
    render(<Fixture method={method} />);
    expect(screen.getByText('MinerU Options')).toBeInTheDocument();
    expect(
      screen.getByRole('switch', { name: /Formula Recognition/ }),
    ).toBeChecked();
    expect(
      screen.getByRole('switch', { name: /Table Recognition/ }),
    ).toBeChecked();
    expect(useModelTree).toHaveBeenCalledWith(
      expect.objectContaining({ resourceTenantId: 'owner-tenant' }),
    );
  });

  it('writes each switch under its PDF setup and preserves explicit false', () => {
    render(<Fixture method="mineru-uuid" explicit />);
    const formula = screen.getByRole('switch', { name: /Formula Recognition/ });
    const table = screen.getByRole('switch', { name: /Table Recognition/ });
    expect(formula).not.toBeChecked();
    expect(table).toBeChecked();
    fireEvent.click(table);
    expect(table).not.toBeChecked();
    const values = JSON.parse(screen.getByTestId('form-values').textContent!);
    expect(values.setups[0]).toMatchObject({
      mineru_formula_enable: false,
      mineru_table_enable: false,
    });
    expect(values).not.toHaveProperty('parser_config');
  });

  it('uses the default selector prefix when requested', () => {
    render(<Fixture method="mineru-uuid" defaultSelector explicit />);
    fireEvent.click(screen.getByRole('switch', { name: /Table Recognition/ }));
    const values = JSON.parse(screen.getByTestId('form-values').textContent!);
    expect(values.parser_config).toMatchObject({
      mineru_formula_enable: false,
      mineru_table_enable: false,
    });
  });

  it.each(['other-uuid', 'DeepDOC', 'other-mineru-model@instance@Other'])(
    'does not expose MinerU controls for %s',
    (method) => {
      render(<Fixture method={method} />);
      expect(screen.queryByText('MinerU Options')).not.toBeInTheDocument();
    },
  );

  it('can suppress MinerU options on non-PDF forms', () => {
    render(<Fixture method="mineru-uuid" showOptions={false} />);
    expect(screen.queryByText('MinerU Options')).not.toBeInTheDocument();
  });
});

describe('backend-contributed parser options', () => {
  const staticParserIds = [
    'DeepDOC',
    'Plain Text',
    'Docling',
    'OpenDataLoader',
    'TCADP Parser',
    'MonkeyOCRv2',
  ];

  it('keeps the static parser list when the extension is empty', () => {
    render(<Fixture method="DeepDOC" defaultSelector />);
    const ids = (mockTreeProps.current.data as Array<{ id: string }>).map(
      (node) => node.id,
    );
    expect(ids).toEqual(staticParserIds);
  });

  it('never renders hardware-suffixed parser options after the static list', () => {
    render(<Fixture method="DeepDOC" defaultSelector />);
    const ids = (mockTreeProps.current.data as Array<{ id: string }>).map(
      (node) => node.id,
    );
    expect(ids).toEqual(staticParserIds);
  });

  it('never renders hardware-suffixed options in an explicit option list', () => {
    render(
      <Fixture
        method="DeepDOC"
        optionsWithoutLLM={[{ value: 'DeepDOC', label: 'DeepDOC' }]}
      />,
    );
    const ids = (mockTreeProps.current.data as Array<{ id: string }>).map(
      (node) => node.id,
    );
    expect(ids).toEqual(['DeepDOC']);
  });
});

describe('Unlimited-OCR-2 PDF instance selection', () => {
  const layoutRecognizerField = 'setups.0.layout_recognizer';
  const composite = 'Unlimited-OCR-2@east@Unlimited-OCR-2';
  const modelTreeMock = jest.mocked(useModelTree);
  const defaultModelTree = modelTreeMock.getMockImplementation()!;

  beforeEach(() => {
    const models = (
      [
        ['east', 'other-tenant', 'model-other-tenant'],
        ['east', 'owner-tenant', 'model-owner-tenant'],
        ['west', 'other-tenant', 'model-foreign'],
        ['default', undefined, 'model-local'],
      ] as const
    ).map(([instance, tenant, id]) => ({
      model_id: id,
      tenant_id: tenant,
      name: 'Unlimited-OCR-2',
      provider_name: 'Unlimited-OCR-2',
      instance_name: instance,
      provider_id: `provider-${tenant}`,
      instance_id: `instance-${id}`,
      model_type: ['ocr'],
    }));
    modelTreeMock.mockImplementation((options) => ({
      ...defaultModelTree(options),
      allAddedModels: models,
    }));
  });

  afterEach(() => {
    modelTreeMock.mockImplementation(defaultModelTree);
  });

  it('writes both fields, keeps the options and clears the model when switching parsers', async () => {
    render(
      <Fixture
        method="deepdoc"
        layoutRecognizerField={layoutRecognizerField}
      />,
    );
    await act(async () =>
      mockTreeProps.current.onChange!('model-owner-tenant'),
    );
    expect(values().setups[0]).toMatchObject({
      parse_method: 'unlimited-ocr-2',
      layout_recognizer: 'model-owner-tenant',
    });
    expect(mockTreeProps.current.value).toBe('model-owner-tenant');
    expect(screen.getByText('Unlimited-OCR-2 Options')).toBeInTheDocument();
    await act(async () => mockTreeProps.current.onChange!('Plain Text'));
    expect(values().setups[0]).toMatchObject({
      parse_method: 'Plain Text',
      layout_recognizer: '',
    });
    expect(
      screen.queryByText('Unlimited-OCR-2 Options'),
    ).not.toBeInTheDocument();
  });

  it.each([
    ['unlimited-ocr-2', 'model-owner-tenant', 'model-owner-tenant'],
    ['unlimited_ocr', composite, 'model-owner-tenant'],
    [
      'unlimited-ocr-2',
      'Unlimited-OCR-2@east@Unlimited-OCR',
      'model-owner-tenant',
    ],
    ['unlimited-ocr', composite + '#other-tenant', composite + '#other-tenant'],
    ['unlimited-ocr', composite + '#owner-tenant', composite + '#owner-tenant'],
    ['unlimited-ocr-2', 'Unlimited-OCR-2@Unlimited-OCR', 'model-local'],
    [
      'unlimited-ocr-2',
      'Unlimited-OCR-2@west@Unlimited-OCR-2',
      'Unlimited-OCR-2@west@Unlimited-OCR-2',
    ],
    ['unlimited-ocr-2', 'unlimited_ocr', ''],
    [composite, 'Unlimited-OCR-2', 'model-owner-tenant'],
    [composite, '', 'model-owner-tenant'],
    ['', composite, 'model-owner-tenant'],
    ['', 'model-owner-tenant', 'model-owner-tenant'],
    ['model-owner-tenant', '', 'model-owner-tenant'],
  ])(
    'restores %s / %s without rewriting the saved setup',
    (method, reference, selected) => {
      render(
        <Fixture
          method={method}
          layoutRecognizerField={layoutRecognizerField}
          layoutRecognizer={reference}
        />,
      );
      expect(mockTreeProps.current.value).toBe(selected);
      expect(screen.getByText('Unlimited-OCR-2 Options')).toBeInTheDocument();
      expect(values().setups[0]).toMatchObject({
        parse_method: method,
        layout_recognizer: reference,
      });
    },
  );

  it('restores a layout-only selection without writing a parse method', () => {
    render(
      <Fixture
        layoutRecognizerField={layoutRecognizerField}
        layoutRecognizer={composite}
      />,
    );
    expect(mockTreeProps.current.value).toBe('model-owner-tenant');
    expect(screen.getByText('Unlimited-OCR-2 Options')).toBeInTheDocument();
    expect(values().setups[0]).not.toHaveProperty('parse_method');
  });

  it('keeps single-field pickers on the model ID', async () => {
    render(<Fixture method="deepdoc" defaultSelector />);
    await act(async () =>
      mockTreeProps.current.onChange!('model-owner-tenant'),
    );
    expect(values().parser_config).toEqual({
      layout_recognize: 'model-owner-tenant',
    });
  });
});

/** The DeepDoc tree the backend synthesizes, plus one unrelated provider. */
const deepDocModels = [
  {
    model_id: 'deepdoc',
    name: 'deepdoc',
    provider_name: 'DeepDoc',
    provider_id: 'virtual-provider',
    instance_id: 'builtin-default-deepdoc',
    instance_name: 'Built In Instance',
    model_type: ['ocr'],
  },
  {
    model_id: 'deepdoc@default@infiniflow',
    name: 'deepdoc',
    provider_name: 'DeepDoc',
    provider_id: 'virtual-provider',
    instance_id: 'inmemory',
    instance_name: 'Local in-process',
    model_type: ['ocr'],
  },
  {
    model_id: 'tenant-model-id',
    name: 'deepdoc',
    provider_name: 'DeepDoc',
    provider_id: 'provider-id',
    instance_id: 'instance-id',
    instance_name: 'deepdoc-gpu',
    model_type: ['ocr'],
  },
  {
    model_id: 'mineru-uuid',
    name: 'mineru',
    provider_name: 'MinerU',
    provider_id: 'p',
    instance_id: 'i',
    instance_name: 'mineru-instance',
    model_type: ['ocr'],
  },
];

const deepDocTree = [
  {
    id: 'DeepDoc',
    title: 'DeepDoc',
    children: [
      {
        id: 'DeepDoc||virtual-provider||builtin-default-deepdoc',
        title: 'Built In Instance',
        children: [{ id: 'deepdoc', title: 'deepdoc' }],
      },
      {
        id: 'DeepDoc||virtual-provider||inmemory',
        title: 'Local in-process',
        children: [{ id: 'deepdoc@default@infiniflow', title: 'deepdoc' }],
      },
      {
        id: 'DeepDoc||provider-id||instance-id',
        title: 'deepdoc-gpu',
        children: [{ id: 'tenant-model-id', title: 'deepdoc' }],
      },
    ],
  },
  {
    id: 'MinerU',
    title: 'MinerU',
    children: [
      {
        id: 'MinerU||p||i',
        title: 'mineru-instance',
        children: [{ id: 'mineru-uuid', title: 'mineru' }],
      },
    ],
  },
];

function mockDeepDocModels() {
  (useModelTree as jest.Mock).mockReturnValue({
    treeData: deepDocTree,
    models: deepDocModels,
    allAddedModels: deepDocModels,
    isFetched: true,
    isError: false,
  });
}

function mockDeepDocModelsWithoutBuiltin() {
  const models = deepDocModels.filter((m) => m.model_id !== 'deepdoc');
  const tree = [
    {
      ...deepDocTree[0],
      children: deepDocTree[0].children.filter(
        (instance) => instance.title !== 'Built In Instance',
      ),
    },
    deepDocTree[1],
  ];
  (useModelTree as jest.Mock).mockReturnValue({
    treeData: tree,
    models,
    allAddedModels: models,
    isFetched: true,
    isError: false,
  });
}

function values() {
  return JSON.parse(screen.getByTestId('form-values').textContent!);
}

describe('Unified parse_method / layout_recognizer contract', () => {
  const modelTreeMock = jest.mocked(useModelTree);
  const defaultModelTree = modelTreeMock.getMockImplementation()!;

  beforeEach(() => {
    modelTreeMock.mockImplementation((options) => ({
      ...defaultModelTree(options),
      treeData: [
        { id: 'XiaomiOCR', title: 'XiaomiOCR' },
        { id: 'OvisOCR3', title: 'OvisOCR3' },
        { id: 'Other', title: 'Other' },
      ],
    }));
  });

  afterEach(() => {
    modelTreeMock.mockImplementation(defaultModelTree);
  });

  it.each([
    { name: 'upload parser', defaultSelector: true },
    { name: 'presentation parser', defaultSelector: false },
  ])('hides PDF engines in $name', ({ defaultSelector }) => {
    render(
      <Fixture
        method="deepdoc"
        defaultSelector={defaultSelector}
        optionsWithoutLLM={
          defaultSelector ? undefined : [{ value: 'DeepDOC', label: 'DeepDOC' }]
        }
      />,
    );
    expect(mockTreeProps.current.data).not.toContainEqual(
      expect.objectContaining({ id: 'XiaomiOCR' }),
    );
    expect(mockTreeProps.current.data).not.toContainEqual(
      expect.objectContaining({ id: 'OvisOCR3' }),
    );
    expect(mockTreeProps.current.data).toContainEqual(
      expect.objectContaining({ id: 'Other' }),
    );
  });

  it.each([
    ['mineru-uuid', 'mineru'],
    ['xiaomi-uuid', 'xiaomiocr'],
    ['ovis-uuid', 'ovisocr3'],
  ])(
    'writes %s as an engine token plus instance selector',
    async (nodeId, engine) => {
      render(
        <Fixture
          method="deepdoc"
          layoutRecognizerField="setups.0.layout_recognizer"
        />,
      );
      expect(mockTreeProps.current.data).toContainEqual(
        expect.objectContaining({ id: 'XiaomiOCR' }),
      );
      expect(mockTreeProps.current.data).toContainEqual(
        expect.objectContaining({ id: 'OvisOCR3' }),
      );
      await act(async () => {
        await mockTreeProps.current.onChange!(nodeId);
      });
      expect(values().setups[0]).toMatchObject({
        parse_method: engine,
        layout_recognizer: nodeId,
      });
      expect(mockTreeProps.current.value).toBe(nodeId);
    },
  );

  it.each([
    ['xiaomiocr', 'xiaomi-uuid', 'xiaomi-uuid'],
    ['xiaomiocr', 'SeerRay-Lab/Xiaomi-OCR-0@default@XiaomiOCR', 'xiaomi-uuid'],
    ['ovisocr3', 'ovis-uuid', 'ovis-uuid'],
    ['ovisocr3', 'ATH-MaaS/OvisOCR3@local@OvisOCR3', 'ovis-uuid'],
  ])(
    'restores the %s selection %s when the form opens',
    (method, reference, expected) => {
      render(
        <Fixture
          method={method}
          layoutRecognizer={reference}
          layoutRecognizerField="setups.0.layout_recognizer"
        />,
      );
      expect(mockTreeProps.current.value).toBe(expected);
    },
  );
});

describe('DeepDoc instance selection scoped to the PDF parser', () => {
  beforeEach(() => {
    mockDeepDocModels();
  });

  it('removes the DeepDOC static option only when opted in', () => {
    render(
      <Fixture
        method="DeepDOC"
        layoutRecognizerField="setups.0.layout_recognizer"
      />,
    );
    const ids = (mockTreeProps.current.data as Array<{ id: string }>).map(
      (node) => node.id,
    );
    expect(ids).not.toContain('DeepDOC');
    expect(ids).toContain('Plain Text');
  });

  it('normalizes a stored DeepDOC value to lowercase', () => {
    render(
      <Fixture
        method="DeepDOC"
        layoutRecognizerField="setups.0.layout_recognizer"
      />,
    );
    expect(mockTreeProps.current.value).toBe('deepdoc');
  });

  it.each([
    ['deepdoc@default@infiniflow', 'deepdoc@default@infiniflow'],
    ['instance-id', 'tenant-model-id'],
  ])(
    'restores the selected DeepDoc node for stored instance %s',
    (instanceId, nodeId) => {
      render(
        <Fixture
          method="deepdoc"
          layoutRecognizerField="setups.0.layout_recognizer"
          layoutRecognizer={instanceId}
        />,
      );
      expect(mockTreeProps.current.value).toBe(nodeId);
    },
  );

  it('does not treat a stored model_id as a valid instance selection', () => {
    render(
      <Fixture
        method="deepdoc"
        layoutRecognizerField="setups.0.layout_recognizer"
        layoutRecognizer="tenant-model-id"
      />,
    );
    expect(mockTreeProps.current.value).not.toBe('tenant-model-id');
  });

  it('ignores a stale instance field when the parser method is not DeepDoc', () => {
    render(
      <Fixture
        method="mineru-uuid"
        layoutRecognizerField="setups.0.layout_recognizer"
        layoutRecognizer="tenant-model-id"
      />,
    );
    expect(mockTreeProps.current.value).toBe('mineru-uuid');
  });

  it('falls back to Local in-process when no Built In node is synthesized', () => {
    mockDeepDocModelsWithoutBuiltin();
    render(
      <Fixture
        method="deepdoc"
        layoutRecognizerField="setups.0.layout_recognizer"
      />,
    );
    expect(mockTreeProps.current.value).toBe('deepdoc@default@infiniflow');
  });

  it('leaves composite model values untouched', () => {
    render(
      <Fixture
        method="model@instance@MinerU"
        layoutRecognizerField="setups.0.layout_recognizer"
      />,
    );
    expect(mockTreeProps.current.value).toBe('model@instance@MinerU');
  });

  it('turns DeepDoc and MinerU instance nodes into leaves carrying model_id', () => {
    render(
      <Fixture
        method="deepdoc"
        layoutRecognizerField="setups.0.layout_recognizer"
      />,
    );
    const provider = (mockTreeProps.current.data as Array<any>).find(
      (node) => node.id === 'DeepDoc',
    );
    expect(provider.children.map((node: any) => node.id)).toEqual([
      'deepdoc',
      'deepdoc@default@infiniflow',
      'tenant-model-id',
    ]);
    expect(provider.children.every((node: any) => !node.children)).toBe(true);

    const other = (mockTreeProps.current.data as Array<any>).find(
      (node) => node.id === 'MinerU',
    );
    // MinerU is collapsed too: leaves carry model_id, show the instance name.
    expect(other.children.every((node: any) => !node.children)).toBe(true);
    expect(other.children[0]).toMatchObject({ id: 'mineru-uuid' });
  });

  it.each([
    ['deepdoc', ''],
    ['deepdoc@default@infiniflow', 'deepdoc@default@infiniflow'],
    ['tenant-model-id', 'instance-id'],
  ])(
    'writes both fields when a DeepDoc instance %s is selected',
    async (nodeId, instanceID) => {
      render(
        <Fixture
          method="deepdoc"
          layoutRecognizerField="setups.0.layout_recognizer"
        />,
      );
      await act(async () => {
        await mockTreeProps.current.onChange!(nodeId);
      });
      expect(values().setups[0]).toMatchObject({
        parse_method: 'deepdoc',
        layout_recognizer: instanceID,
      });
    },
  );

  it('collapses MinerU instance nodes into leaves showing the instance name', () => {
    render(
      <Fixture
        method="mineru"
        layoutRecognizerField="setups.0.layout_recognizer"
      />,
    );
    const provider = (mockTreeProps.current.data as Array<any>).find(
      (node) => node.id === 'MinerU',
    );
    // Model layer collapsed: leaves carry model_id but display the instance name.
    expect(provider.children.every((node: any) => !node.children)).toBe(true);
    expect(provider.children[0]).toMatchObject({
      id: 'mineru-uuid',
      title: 'mineru-instance',
    });
  });

  it('derives the selected MinerU node from a stored instance_id', () => {
    // Saving a MinerU instance stores its instance_id in layout_recognizer.
    // Reopening must map that back to the model_id TreeNode id so the tree
    // shows the instance name instead of a bare uuid.
    render(
      <Fixture
        method="mineru"
        layoutRecognizerField="setups.0.layout_recognizer"
        layoutRecognizer="i"
      />,
    );
    expect(mockTreeProps.current.value).toBe('mineru-uuid');
  });

  it('puts the DeepDoc tree before other parser options', () => {
    render(
      <Fixture
        method="deepdoc"
        layoutRecognizerField="setups.0.layout_recognizer"
      />,
    );
    const nodes = mockTreeProps.current.data as Array<{ id: string }>;
    expect(nodes[0].id).toBe('DeepDoc');
  });

  it('clears the instance field when switching to another parser', async () => {
    render(
      <Fixture
        method="deepdoc"
        layoutRecognizerField="setups.0.layout_recognizer"
        layoutRecognizer="tenant-model-id"
      />,
    );
    await act(async () => {
      await mockTreeProps.current.onChange!('mineru');
    });
    expect(values().setups[0]).toMatchObject({
      parse_method: 'mineru',
      layout_recognizer: '',
    });
  });

  it('leaves the tree and single-field writes untouched without the opt-in prop', async () => {
    render(<Fixture method="DeepDOC" />);
    const provider = (mockTreeProps.current.data as Array<any>).find(
      (node) => node.id === 'DeepDoc',
    );
    expect(provider.children[0].children).toHaveLength(1);
    expect(mockTreeProps.current.value).toBe('DeepDOC');
    await act(async () => {
      await mockTreeProps.current.onChange!('deepdoc');
    });
    expect(values().setups[0].parse_method).toBe('deepdoc');
    expect(values().setups[0].layout_recognizer).toBe('');
  });
});
