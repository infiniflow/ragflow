import { createInstance } from 'i18next';
import { applyPersianDocumentDirection } from './persian-direction';

describe('Persian document direction', () => {
  test.each(['fa', 'fa-IR', 'fa-AF', 'FA-ir'])('recognizes %s', (lng) => {
    applyPersianDocumentDirection(document.documentElement, lng);
    expect(document.documentElement.dir).toBe('rtl');
  });

  test.each(['en', 'zh-Hans', 'ar', 'farsi', '', undefined])(
    'preserves existing LTR direction for %s',
    (lng) => {
      applyPersianDocumentDirection(document.documentElement, lng);
      expect(document.documentElement.dir).toBe('ltr');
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
    applyPersianDocumentDirection(
      document.documentElement,
      instance.resolvedLanguage,
    );
    expect(document.documentElement.dir).toBe('ltr');

    instance.addResourceBundle('fa', 'translation', { hello: 'سلام' });
    await instance.changeLanguage('fa');
    expect(instance.resolvedLanguage).toBe('fa');
    applyPersianDocumentDirection(
      document.documentElement,
      instance.resolvedLanguage,
    );
    expect(document.documentElement.dir).toBe('rtl');

    await instance.changeLanguage('en');
    applyPersianDocumentDirection(
      document.documentElement,
      instance.resolvedLanguage,
    );
    expect(document.documentElement.dir).toBe('ltr');
  });
});
