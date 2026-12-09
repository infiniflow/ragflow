/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import { render } from '@testing-library/react';
import { AgentBackground } from './background';
import {
  canvasBackgroundForSave,
  canvasBackgroundFromGlobals,
  parseCanvasBackground,
  readStoredCanvasBackground,
  rememberCanvasBackground,
  writeStoredCanvasBackground,
} from './canvas-background';

const jpeg = 'data:image/jpeg;base64,' + 'a'.repeat(8);

describe('canvas background', () => {
  it('keeps only a safe color or jpeg background', () => {
    expect(parseCanvasBackground(null)).toEqual({ mode: 'default' });
    expect(parseCanvasBackground({ mode: 'color', color: '#112233' })).toEqual({
      mode: 'color',
      color: '#112233',
    });
    expect(
      parseCanvasBackground({ mode: 'color', color: 'red;background:url(x)' }),
    ).toEqual({ mode: 'default' });
    expect(
      parseCanvasBackground({ mode: 'image', image: jpeg, color: '#112233' }),
    ).toEqual({ mode: 'image', image: jpeg, color: '#112233' });
    expect(
      parseCanvasBackground({
        mode: 'image',
        image: 'https://example.test/bg.jpg',
      }),
    ).toEqual({ mode: 'default' });
  });

  it('reads the setting stored on agent globals', () => {
    expect(
      canvasBackgroundFromGlobals({
        'sys.canvas_background': { mode: 'color', color: '#0f2744' },
      }),
    ).toEqual({ mode: 'color', color: '#0f2744' });
  });

  it('patches a later save with the background chosen in this session', () => {
    rememberCanvasBackground('agent-1', { mode: 'color', color: '#111827' });
    expect(
      canvasBackgroundForSave('agent-1', {
        globals: { 'sys.query': '' },
        graph: {},
      }),
    ).toEqual({
      globals: {
        'sys.query': '',
        'sys.canvas_background': { mode: 'color', color: '#111827' },
      },
      graph: {},
    });
    expect(canvasBackgroundForSave('agent-2', { globals: {} })).toEqual({
      globals: {},
    });
    expect(canvasBackgroundForSave('agent-1', undefined)).toBeUndefined();
  });

  it('ignores blocked session storage', () => {
    const original = Object.getOwnPropertyDescriptor(window, 'sessionStorage');
    Object.defineProperty(window, 'sessionStorage', {
      configurable: true,
      get() {
        throw new DOMException('blocked', 'SecurityError');
      },
    });
    expect(readStoredCanvasBackground('agent-1')).toBeUndefined();
    expect(() =>
      writeStoredCanvasBackground('agent-1', { mode: 'default' }),
    ).not.toThrow();
    if (original) Object.defineProperty(window, 'sessionStorage', original);
  });

  it('draws dots only for the default surface', () => {
    const { container, rerender } = render(<AgentBackground />);
    expect(container.querySelectorAll('div')).toHaveLength(2);
    expect(container.firstChild).toHaveStyle({
      backgroundColor: 'rgb(var(--bg-canvas))',
    });

    rerender(<AgentBackground setting={{ mode: 'color', color: '#112233' }} />);
    expect(container.querySelectorAll('div')).toHaveLength(1);
    expect(container.firstChild).toHaveStyle({ backgroundColor: '#112233' });
    expect((container.firstChild as HTMLElement).style.backgroundImage).toBe(
      '',
    );

    rerender(
      <AgentBackground
        setting={{ mode: 'image', image: jpeg, color: '#112233' }}
      />,
    );
    expect(container.querySelectorAll('div')).toHaveLength(1);
    expect(
      (container.firstChild as HTMLElement).style.backgroundImage,
    ).toContain('data:image/jpeg');
  });
});
