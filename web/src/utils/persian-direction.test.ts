import { createInstance } from 'i18next';
import { persianDirection } from './persian-direction';

describe('Persian direction', () => {
  test.each(['fa', 'fa-IR', 'fa-AF', 'FA-ir'])('recognizes %s', (lng) => {
    expect(persianDirection(lng)).toBe('rtl');
  });

  test.each(['en', 'zh-Hans', 'ar', 'farsi', '', undefined])(
    'preserves existing LTR direction for %s',
    (lng) => {
      expect(persianDirection(lng)).toBe('ltr');
    },
  );

  test('uses the loaded language instead of the requested language', async () => {
    const instance = createInstance();
    await instance.init({
      lng: 'en',
      fallbackLng: 'en',
      resources: { en: { translation: { hello: 'Hello' } } },
    });

    await instance.changeLanguage('fa');
    expect(instance.language).toBe('fa');
    expect(instance.resolvedLanguage).toBe('en');
    expect(persianDirection(instance.resolvedLanguage)).toBe('ltr');

    instance.addResourceBundle('fa', 'translation', { hello: 'سلام' });
    await instance.changeLanguage('fa');
    expect(instance.resolvedLanguage).toBe('fa');
    expect(persianDirection(instance.resolvedLanguage)).toBe('rtl');

    await instance.changeLanguage('en');
    expect(persianDirection(instance.resolvedLanguage)).toBe('ltr');
  });
});
