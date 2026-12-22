import { FormFieldType } from '@/components/dynamic-form';
import {
  ChatChannelKey,
  getChatChannelFields,
  getChatChannelFormDefaultValues,
} from './index';

describe('WeCom channel configuration', () => {
  it('offers a Naive or Agentic RAG mode', () => {
    const field = getChatChannelFields(ChatChannelKey.WECOM).find(
      (candidate) => candidate.name === 'config.reasoning',
    );

    expect(field?.type).toBe(FormFieldType.Select);
    expect(field?.options).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          label: 'Inherit assistant setting',
          value: '',
        }),
        expect.objectContaining({ label: 'Naive', value: '0' }),
        expect.objectContaining({ label: 'Agentic', value: '5' }),
      ]),
    );
  });

  it.each<[string, Record<string, unknown>, string]>([
    [
      'numeric zero overrides the fallback',
      { reasoning: 0, credential: { reasoning: 5 } },
      '0',
    ],
    ['numeric five', { reasoning: 5 }, '5'],
    ['Naive label', { reasoning: ' Naive ' }, '0'],
    ['Agentic label', { reasoning: ' AGENTIC ' }, '5'],
    ['numeric credential fallback', { credential: { reasoning: 5 } }, '5'],
    [
      'credential fallback for a null override',
      { reasoning: null, credential: { reasoning: ' naive ' } },
      '0',
    ],
    [
      'explicit inheritance overrides the fallback',
      { reasoning: '', credential: { reasoning: 5 } },
      '',
    ],
    [
      'unknown override does not use the fallback',
      { reasoning: 'deep', credential: { reasoning: 5 } },
      '',
    ],
    ['no override or fallback', {}, ''],
  ])('initializes the editor for %s', (_label, config, expected) => {
    const record = {
      id: 'channel',
      name: 'Support',
      channel: ChatChannelKey.WECOM,
      config,
      status: 'enabled',
      tenant_id: 'workspace',
    };

    const values = getChatChannelFormDefaultValues(
      ChatChannelKey.WECOM,
      record,
    );

    expect(values).toMatchObject({
      id: record.id,
      name: record.name,
      config: {
        reasoning: expected,
        credential: { connection_type: 'webhook' },
      },
    });
  });
});
