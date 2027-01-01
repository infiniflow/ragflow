import {
  CanvasBackgroundMode,
  CanvasBackgroundSetting,
} from '@/interfaces/database/agent';

export const DefaultCanvasBackground: CanvasBackgroundSetting = {
  mode: CanvasBackgroundMode.Default,
};

export const CanvasBackgroundPresets = [
  '#f4f4f5',
  '#e7e5e4',
  '#fef3c7',
  '#dbeafe',
  '#111111',
  '#1f2937',
  '#1e293b',
  '#0f2744',
] as const;

// common.DefaultMaxJSONRequestBodyBytes is 1 MiB for the whole JSON request.
// A background image has to leave room for the rest of the canvas DSL, or
// Save, Publish, Run, and import reject the payload before any graph is stored.
const JsonRequestBudget = 1 << 20;
const CanvasDslReserve = 256 << 10;
const MaxImageCharacters = JsonRequestBudget - CanvasDslReserve;
const JpegDataUrl = /^data:image\/jpeg;base64,[a-z0-9+/]+={0,2}$/i;

const LightHeaderChrome = 'canvas-header-on-light';
const DarkHeaderChrome = 'canvas-header-on-dark';
// Same sRGB pair as --canvas-header-ink-on-light / --canvas-header-ink-on-dark.
const DarkHeaderText = '#161618';
const LightHeaderText = '#f6f6f7';

export const ImageHeaderPlate = 'canvas-header-plate';

function normalizeHex(value: string): string | undefined {
  const match = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(value.trim());
  if (!match) return undefined;
  const hex = match[1];
  const full =
    hex.length === 3
      ? hex
          .split('')
          .map((channel) => channel + channel)
          .join('')
      : hex;
  return `#${full.toLowerCase()}`;
}

function safeImage(value: unknown): string | undefined {
  if (typeof value !== 'string' || value.length > MaxImageCharacters) {
    return undefined;
  }
  return JpegDataUrl.test(value) ? value : undefined;
}

export function parseCanvasBackground(value: unknown): CanvasBackgroundSetting {
  if (!value || typeof value !== 'object') return DefaultCanvasBackground;
  const raw = value as Partial<CanvasBackgroundSetting>;
  if (
    raw.mode === CanvasBackgroundMode.Color &&
    typeof raw.color === 'string'
  ) {
    const color = normalizeHex(raw.color);
    if (color) return { mode: CanvasBackgroundMode.Color, color };
  }
  if (raw.mode === CanvasBackgroundMode.Image) {
    const image = safeImage(raw.image);
    if (image) {
      const color =
        typeof raw.color === 'string' ? normalizeHex(raw.color) : undefined;
      return color
        ? { mode: CanvasBackgroundMode.Image, image, color }
        : { mode: CanvasBackgroundMode.Image, image };
    }
  }
  return DefaultCanvasBackground;
}

export function canvasBackgroundKey(value: unknown): string {
  const parsed = parseCanvasBackground(value);
  if (parsed.mode === CanvasBackgroundMode.Color)
    return `color:${parsed.color}`;
  if (parsed.mode === CanvasBackgroundMode.Image)
    return `image:${parsed.image}`;
  return 'default';
}

function srgbChannel(value: number): number {
  const channel = value / 255;
  if (channel <= 0.04045) return channel / 12.92;
  return ((channel + 0.055) / 1.055) ** 2.4;
}

export function relativeLuminance(hex: string): number {
  const normalized = normalizeHex(hex);
  if (!normalized) return 0;
  const raw = normalized.slice(1);
  const red = Number.parseInt(raw.slice(0, 2), 16);
  const green = Number.parseInt(raw.slice(2, 4), 16);
  const blue = Number.parseInt(raw.slice(4, 6), 16);
  return (
    0.2126 * srgbChannel(red) +
    0.7152 * srgbChannel(green) +
    0.0722 * srgbChannel(blue)
  );
}

function contrastRatio(background: string, foreground: string): number {
  const left = relativeLuminance(background);
  const right = relativeLuminance(foreground);
  const lighter = Math.max(left, right);
  const darker = Math.min(left, right);
  return (lighter + 0.05) / (darker + 0.05);
}

export function canvasHeaderChrome(value: unknown): {
  header: string;
  plate: string;
} {
  const setting = parseCanvasBackground(value);
  if (setting.mode === CanvasBackgroundMode.Image) {
    return { header: '', plate: ImageHeaderPlate };
  }
  if (setting.mode === CanvasBackgroundMode.Color && setting.color) {
    const darkText = contrastRatio(setting.color, DarkHeaderText);
    const lightText = contrastRatio(setting.color, LightHeaderText);
    return {
      header: darkText >= lightText ? LightHeaderChrome : DarkHeaderChrome,
      plate: '',
    };
  }
  return { header: '', plate: '' };
}

function renderJpeg(
  bitmap: ImageBitmap,
  maxEdge: number,
  quality: number,
): string {
  const scale = Math.min(1, maxEdge / Math.max(bitmap.width, bitmap.height, 1));
  const width = Math.max(1, Math.round(bitmap.width * scale));
  const height = Math.max(1, Math.round(bitmap.height * scale));
  const canvas = document.createElement('canvas');
  canvas.width = width;
  canvas.height = height;
  const context = canvas.getContext('2d');
  if (!context) throw new Error('invalid-image');
  context.fillStyle = '#ffffff';
  context.fillRect(0, 0, width, height);
  context.drawImage(bitmap, 0, 0, width, height);
  return canvas.toDataURL('image/jpeg', quality);
}

export async function readCanvasBackgroundImage(file: File): Promise<string> {
  if (!file.type.startsWith('image/')) {
    throw new Error('invalid-image');
  }
  let bitmap: ImageBitmap;
  try {
    bitmap = await createImageBitmap(file);
  } catch {
    throw new Error('invalid-image');
  }
  try {
    const attempts: Array<[number, number]> = [
      [1600, 0.82],
      [1280, 0.6],
      [960, 0.55],
      [640, 0.45],
    ];
    for (const [edge, quality] of attempts) {
      const dataUrl = renderJpeg(bitmap, edge, quality);
      if (dataUrl.length <= MaxImageCharacters) return dataUrl;
    }
    throw new Error('too-large');
  } finally {
    bitmap.close();
  }
}
