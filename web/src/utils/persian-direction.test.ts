import { persianDirection } from './persian-direction';

describe('Persian UI direction', () => {
  test.each(['fa', 'fa-IR', 'fa-AF', 'FA-ir'])('recognizes %s', (language) => {
    expect(persianDirection(language)).toBe('rtl');
  });

  test.each(['en', 'zh-Hans', 'ar', 'farsi', '', undefined])(
    'preserves existing direction for %s',
    (language) => {
      expect(persianDirection(language)).toBeUndefined();
    },
  );
});
