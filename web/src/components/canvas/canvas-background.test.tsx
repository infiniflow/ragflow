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
  applyCanvasBackground,
  canvasBackgroundFromDsl,
  canvasBackgroundFromGlobals,
  canvasHeaderChromeClass,
  canvasSurfaceIsLight,
  parseCanvasBackground,
  readStoredCanvasBackground,
  writeStoredCanvasBackground,
} from './canvas-background';

const jpeg = 'data:image/jpeg;base64,' + 'a'.repeat(8);

describe('canvas background', () => {
  it('picks header text that stays readable on the canvas color', () => {
    expect(canvasSurfaceIsLight('#f8fafc')).toBe(true);
    expect(canvasSurfaceIsLight('#fef3c7')).toBe(true);
    expect(canvasSurfaceIsLight('#0b0f14')).toBe(false);
    expect(canvasSurfaceIsLight('#1e293b')).toBe(false);
    expect(
      canvasHeaderChromeClass({ mode: 'color', color: '#f8fafc' }),
    ).toContain('text-[#161618]');
    expect(
      canvasHeaderChromeClass({ mode: 'color', color: '#0b0f14' }),
    ).toContain('text-[#f6f6f7]');
    expect(canvasHeaderChromeClass({ mode: 'default' })).toBe('');
    expect(
      canvasHeaderChromeClass({
        mode: 'image',
        image: 'data:image/jpeg;base64,aaaa',
      }),
    ).toContain('bg-bg-base/90');
  });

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

  it('reads the setting stored on the draft or a legacy global', () => {
    expect(
      canvasBackgroundFromGlobals({
        'sys.canvas_background': { mode: 'color', color: '#0f2744' },
      }),
    ).toEqual({ mode: 'color', color: '#0f2744' });
    expect(
      canvasBackgroundFromDsl({
        canvas_background: { mode: 'color', color: '#111827' },
        globals: {
          'sys.canvas_background': { mode: 'color', color: '#0f2744' },
        },
      }),
    ).toEqual({ mode: 'color', color: '#111827' });
    expect(
      canvasBackgroundFromDsl({
        canvas_background: { mode: 'default' },
        globals: {
          'sys.canvas_background': { mode: 'color', color: '#111827' },
        },
      }),
    ).toEqual({ mode: 'default' });
    expect(
      canvasBackgroundFromDsl({
        globals: {
          'sys.canvas_background': { mode: 'color', color: '#0f2744' },
        },
      }),
    ).toEqual({ mode: 'color', color: '#0f2744' });
  });

  it('writes the draft background outside sys and drops the legacy key', () => {
    expect(
      applyCanvasBackground(
        {
          globals: {
            'sys.query': '',
            'sys.canvas_background': { mode: 'color', color: '#111827' },
          },
          graph: { nodes: [{ id: 'n1', position: { x: 40, y: 8 } }] },
        },
        { mode: 'default' },
      ),
    ).toEqual({
      globals: { 'sys.query': '' },
      graph: { nodes: [{ id: 'n1', position: { x: 40, y: 8 } }] },
      canvas_background: { mode: 'default' },
    });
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
