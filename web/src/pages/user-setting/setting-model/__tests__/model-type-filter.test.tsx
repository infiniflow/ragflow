import type { IAvailableProvider } from '@/interfaces/database/llm';
import { buildModelTypeOptions } from '../model-type-filter';

const provider = (name: string, model_types: string[]): IAvailableProvider =>
  ({ name, model_types }) as unknown as IAvailableProvider;

describe('buildModelTypeOptions', () => {
  it('counts each provider once per type and orders known types first', () => {
    const options = buildModelTypeOptions([
      provider('a', ['chat', 'embedding']),
      provider('b', ['chat']),
      provider('c', ['chat', 'rerank', 'custom-type']),
    ]);

    expect(options).toEqual([
      { value: 'chat', label: 'LLM', count: 3 },
      { value: 'embedding', label: 'Embedding', count: 1 },
      { value: 'rerank', label: 'Rerank', count: 1 },
      { value: 'custom-type', label: 'custom-type', count: 1 },
    ]);
  });

  it('deduplicates repeated types within one provider', () => {
    const options = buildModelTypeOptions([provider('a', ['chat', 'chat'])]);
    expect(options).toEqual([{ value: 'chat', label: 'LLM', count: 1 }]);
  });

  it('hides document parsing from the filter and counts OCR separately', () => {
    const options = buildModelTypeOptions([
      provider('parser', ['doc_parse']),
      provider('ocr', ['ocr', 'doc_parse']),
    ]);

    expect(options).toEqual([{ value: 'ocr', label: 'OCR', count: 1 }]);
  });

  it('returns an empty list when providers carry no types', () => {
    expect(buildModelTypeOptions([provider('a', [])])).toEqual([]);
  });
});
