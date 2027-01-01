import { readdirSync, readFileSync } from 'fs';
import path from 'path';

const localesDir = path.resolve(__dirname, '..');

// The base URLs the backend joins with the provider's url_suffix.
const { url: catalogUrls } = JSON.parse(
  readFileSync(
    path.resolve(__dirname, '../../../../conf/models/aliyun.json'),
    'utf8',
  ),
) as { url: Record<string, string> };

const tips = readdirSync(localesDir)
  .filter((file) => file.endsWith('.ts') && file !== 'config.ts')
  .map((file) => ({
    file,
    tip: require(path.join(localesDir, file)).default.translation.setting
      ?.tongyiBaseUrlTip as string | undefined,
  }))
  // Locales without the key fall back to English.
  .filter(({ file, tip }) => file === 'en.ts' || tip !== undefined);

describe('Tongyi-Qianwen base URL tip', () => {
  it.each(tips)('$file names the catalog base URLs', ({ tip }) => {
    expect(tip?.match(/https:\/\/[\w./-]*\w/g)).toEqual([
      catalogUrls.default,
      catalogUrls.singapore,
    ]);
  });
});
