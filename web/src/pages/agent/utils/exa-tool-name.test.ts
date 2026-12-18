import { isExaOperator } from './exa-tool-name';

describe('isExaOperator', () => {
  it.each(['ExaSearch', 'exasearch', 'exa', ' exa_search ', 'EXA'])(
    'accepts the Exa alias %p',
    (name) => {
      expect(isExaOperator(name)).toBe(true);
    },
  );

  it.each(['exa_contents', 'execute_sql', 'exesql', '', undefined, 5])(
    'rejects %p',
    (name) => {
      expect(isExaOperator(name)).toBe(false);
    },
  );
});
