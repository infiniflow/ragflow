import { isTidyShortcut } from './use-arrange-canvas';

function tidyKey(target: EventTarget): KeyboardEvent {
  const event = new KeyboardEvent('keydown', {
    code: 'KeyT',
    shiftKey: true,
    altKey: true,
  });
  Object.defineProperty(event, 'target', { value: target });
  return event;
}

describe('isTidyShortcut', () => {
  it('accepts Shift+Alt+T when focus is on the canvas', () => {
    expect(isTidyShortcut(tidyKey(document.body), false)).toBe(true);
  });

  it('ignores Shift+Alt+T while focus is inside a dialog', () => {
    const dialog = document.createElement('div');
    dialog.setAttribute('role', 'dialog');
    const close = document.createElement('button');
    dialog.appendChild(close);
    document.body.appendChild(dialog);
    expect(isTidyShortcut(tidyKey(close), false)).toBe(false);
    dialog.remove();
  });

  it('still accepts the shortcut when focus stays outside an open dialog', () => {
    const dialog = document.createElement('div');
    dialog.setAttribute('role', 'dialog');
    document.body.appendChild(dialog);
    expect(isTidyShortcut(tidyKey(document.body), false)).toBe(true);
    dialog.remove();
  });

  it('ignores the shortcut in a text field and on a read-only canvas', () => {
    const input = document.createElement('input');
    expect(isTidyShortcut(tidyKey(input), false)).toBe(false);
    expect(isTidyShortcut(tidyKey(document.body), true)).toBe(false);
  });
});
