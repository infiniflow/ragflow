import { FormFieldType } from '@/components/dynamic-form';
import { ChatChannelKey, getChatChannelFields } from './index';

describe('WeCom channel configuration', () => {
  it('offers a Naive or Agentic RAG mode', () => {
    const field = getChatChannelFields(ChatChannelKey.WECOM).find(
      (candidate) => candidate.name === 'config.reasoning',
    );

    expect(field?.type).toBe(FormFieldType.Select);
    expect(field?.options).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ label: 'Naive', value: '0' }),
        expect.objectContaining({ label: 'Agentic', value: '5' }),
      ]),
    );
  });
});
