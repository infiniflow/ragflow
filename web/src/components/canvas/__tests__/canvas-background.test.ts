import { canvasHeaderChrome } from '@/components/canvas/canvas-background';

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
});
