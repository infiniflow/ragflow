import { Operator } from '@/constants/agent';
import { toolFormComponentName } from './octen-tool-name';

describe('toolFormComponentName', () => {
  it.each(['OctenSearch', 'octen', 'octensearch', 'octen_search'])(
    'maps %s to the Octen operator',
    (name) => {
      expect(toolFormComponentName(name)).toBe(Operator.OctenSearch);
    },
  );

  it('leaves other tool names unchanged', () => {
    expect(toolFormComponentName('TavilySearch')).toBe('TavilySearch');
    expect(toolFormComponentName(undefined)).toBeUndefined();
  });
});
