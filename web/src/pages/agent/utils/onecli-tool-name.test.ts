import { isOneCLIOperator, isOneCLIToolRecord } from './onecli-tool-name';

describe('isOneCLIOperator', () => {
  it.each(['OneCLIRequest', 'onecli_request', ' onecli ', 'ONECLI'])(
    'accepts the OneCLI alias %p',
    (name) => {
      expect(isOneCLIOperator(name)).toBe(true);
    },
  );

  it.each(['octen', 'onecli_search', '', undefined, 5])(
    'rejects %p',
    (name) => {
      expect(isOneCLIOperator(name)).toBe(false);
    },
  );
});

describe('isOneCLIToolRecord', () => {
  it.each([
    [{ component_name: 'OneCLIRequest' }, true],
    [{ component_name: ' onecli ' }, true],
    [{ name: 'onecli_request' }, true],
    [{ component_name: 'CustomCall', function_name: 'onecli' }, true],
    [
      { component_name: 'Bing', params: { function_name: 'onecli_request' } },
      true,
    ],
    [{ component_name: 'Retrieval', function_name: 'onecli' }, false],
    [{ component_name: 'TinyFishSearch', function_name: 'onecli' }, false],
    [{ component_name: 'Bing', function_name: 'api_call' }, false],
  ])('%j -> %s', (tool, expected) => {
    expect(isOneCLIToolRecord(tool)).toBe(expected);
  });
});
