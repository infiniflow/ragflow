import { BeginQueryType } from '../../constant';
import { BeginQuery } from '../../interface';
import { formatBeginParameterValue } from './format-begin-parameter';

const param = (type: BeginQueryType, value: unknown): BeginQuery =>
  ({ key: 'key', name: 'name', type, value }) as BeginQuery;

describe('formatBeginParameterValue', () => {
  it.each([
    [undefined, '—'],
    [null, '—'],
    ['', '—'],
  ])('shows a placeholder for an empty value %s', (value, expected) => {
    expect(formatBeginParameterValue(param(BeginQueryType.Line, value))).toBe(
      expected,
    );
  });

  it('renders scalar values as text', () => {
    expect(formatBeginParameterValue(param(BeginQueryType.Line, 'Paris'))).toBe(
      'Paris',
    );
    expect(formatBeginParameterValue(param(BeginQueryType.Boolean, true))).toBe(
      'true',
    );
  });

  it('lists the names of the uploaded files', () => {
    const value = [
      { id: 'f1', name: 'a.pdf' },
      { id: 'f2', name: 'b.pdf' },
    ];

    expect(formatBeginParameterValue(param(BeginQueryType.File, value))).toBe(
      'a.pdf, b.pdf',
    );
  });

  it('falls back to the placeholder when the uploaded files have no name', () => {
    expect(
      formatBeginParameterValue(param(BeginQueryType.File, [{ id: 'f1' }])),
    ).toBe('—');
  });

  it('serializes object values', () => {
    expect(
      formatBeginParameterValue(
        param(BeginQueryType.Object, { city: 'Paris' }),
      ),
    ).toBe('{"city":"Paris"}');
  });
});
