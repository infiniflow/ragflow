import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { canvasHeaderChrome } from '@/components/canvas/canvas-background';

const ThemeCss = readFileSync(
  resolve(__dirname, '../../../../tailwind.css'),
  'utf8',
);
const ChromeCss = readFileSync(
  resolve(__dirname, '../../../pages/agent/canvas-header-chrome.css'),
  'utf8',
);
const ContrastSource = readFileSync(
  resolve(__dirname, '../canvas-background.ts'),
  'utf8',
);

const InkOnLight = '--canvas-header-ink-on-light';
const InkOnDark = '--canvas-header-ink-on-dark';
const PlateOnLight = '--canvas-header-plate-on-light';
const PlateOnDark = '--canvas-header-plate-on-dark';

function block(css: string, selector: string): string {
  const start = css.indexOf(selector);
  if (start < 0) throw new Error(`missing ${selector}`);
  const open = css.indexOf('{', start);
  let depth = 0;
  for (let index = open; index < css.length; index += 1) {
    if (css[index] === '{') depth += 1;
    if (css[index] === '}') {
      depth -= 1;
      if (depth === 0) return css.slice(start, index + 1);
    }
  }
  throw new Error(`unclosed ${selector}`);
}

function token(css: string, name: string): string {
  const match = new RegExp(`${name}:\\s*([^;]+);`).exec(css);
  if (!match) throw new Error(`missing ${name}`);
  return match[1].trim();
}

function channels(hex: string): string {
  return [0, 2, 4]
    .map((offset) =>
      String(Number.parseInt(hex.slice(offset + 1, offset + 3), 16)),
    )
    .join(' ');
}

describe('canvasHeaderChrome', () => {
  it('leaves the default header transparent', () => {
    expect(canvasHeaderChrome({ mode: 'default' })).toEqual({
      header: '',
      plate: '',
    });
    expect(canvasHeaderChrome(undefined)).toEqual({ header: '', plate: '' });
  });

  it('uses dark text and a light button plate on a near-white color', () => {
    const chrome = canvasHeaderChrome({ mode: 'color', color: '#f4f4f5' });

    expect(chrome.plate).toBe('');
    expect(chrome.header).toBe('canvas-header-on-light');
  });

  it('uses light text and a dark button plate on a near-black color', () => {
    const chrome = canvasHeaderChrome({ mode: 'color', color: '#111111' });

    expect(chrome.plate).toBe('');
    expect(chrome.header).toBe('canvas-header-on-dark');
  });

  it('uses dark text on a mid-gray where light text would lose contrast', () => {
    const chrome = canvasHeaderChrome({ mode: 'color', color: '#aaaaaa' });

    expect(chrome.plate).toBe('');
    expect(chrome.header).toBe('canvas-header-on-light');
  });

  it('puts header sections on a solid plate over an image', () => {
    const chrome = canvasHeaderChrome({
      mode: 'image',
      image: 'data:image/jpeg;base64,aaaa',
    });

    expect(chrome.header).toBe('');
    expect(chrome.plate).toBe('canvas-header-plate');
  });

  it('paints that pair with surface tokens that ignore the app theme', () => {
    const root = block(ThemeCss, ':root {');
    const dark = block(ThemeCss, '.dark {');
    const darkInk = /const DarkHeaderText = '(#[0-9a-f]{6})'/.exec(
      ContrastSource,
    );
    const lightInk = /const LightHeaderText = '(#[0-9a-f]{6})'/.exec(
      ContrastSource,
    );

    expect(darkInk?.[1]).toBeTruthy();
    expect(lightInk?.[1]).toBeTruthy();
    expect(token(root, InkOnLight)).toBe(channels(darkInk?.[1] ?? ''));
    expect(token(root, InkOnDark)).toBe(channels(lightInk?.[1] ?? ''));
    expect(token(root, PlateOnLight)).toBe('rgb(255 255 255 / 92%)');
    expect(token(root, PlateOnDark)).toBe('rgb(0 0 0 / 55%)');
    expect(dark).not.toContain(InkOnLight);
    expect(dark).not.toContain(InkOnDark);
    expect(dark).not.toContain(PlateOnLight);
    expect(dark).not.toContain(PlateOnDark);

    expect(ChromeCss).toContain(`rgb(var(${InkOnLight}))`);
    expect(ChromeCss).toContain(`rgb(var(${InkOnDark}))`);
    expect(ChromeCss).toContain(`var(${PlateOnLight})`);
    expect(ChromeCss).toContain(`var(${PlateOnDark})`);
    expect(ChromeCss).toContain('var(--bg-base)');
    expect(ChromeCss).not.toMatch(/#[0-9a-f]{3,8}/i);
  });
});
