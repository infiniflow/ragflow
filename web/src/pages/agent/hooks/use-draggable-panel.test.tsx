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

import { fireEvent, render, screen } from "@testing-library/react";
import { clampPanelDelta, useDraggablePanel } from "./use-draggable-panel";

const bounds = { left: 0, top: 84, right: 1000, bottom: 700 };

describe("clampPanelDelta", () => {
  const rect = { left: 700, top: 100, right: 940, bottom: 500 };

  it("passes through moves that stay inside the bounds", () => {
    expect(clampPanelDelta(rect, bounds, -200, 50)).toEqual({ x: -200, y: 50 });
  });

  it("stops at the edges and below the header", () => {
    expect(clampPanelDelta(rect, bounds, 500, 500)).toEqual({ x: 60, y: 200 });
    expect(clampPanelDelta(rect, bounds, -5000, -5000)).toEqual({
      x: -700,
      y: -16,
    });
  });
});

function Harness() {
  const { panelRef, panelStyle, handleProps } =
    useDraggablePanel<HTMLDivElement>(84);
  return (
    <div data-testid="container">
      <div ref={panelRef} data-testid="panel" style={panelStyle}>
        <div data-testid="handle" {...handleProps} />
        <input data-testid="input" />
      </div>
    </div>
  );
}

describe("useDraggablePanel", () => {
  beforeAll(() => {
    // jsdom has no layout nor pointer capture.
    HTMLElement.prototype.setPointerCapture = jest.fn();
    HTMLElement.prototype.releasePointerCapture = jest.fn();
    HTMLElement.prototype.hasPointerCapture = jest.fn(() => true);
    // Older jsdom versions do not implement PointerEvent.
    if (!window.PointerEvent) {
      class PointerEventPolyfill extends MouseEvent {
        pointerId: number;
        constructor(type: string, init: PointerEventInit = {}) {
          super(type, init);
          this.pointerId = init.pointerId ?? 0;
        }
      }
      (window as any).PointerEvent = PointerEventPolyfill;
    }
  });

  it("moves the panel by the pointer delta and does not leak events to the canvas", () => {
    const outer = jest.fn();
    render(
      <div onPointerDown={outer} onPointerMove={outer}>
        <Harness />
      </div>,
    );
    const panel = screen.getByTestId("panel");
    const container = screen.getByTestId("container");
    jest.spyOn(container, "getBoundingClientRect").mockReturnValue({
      left: 0,
      top: 0,
      right: 1000,
      bottom: 800,
      width: 1000,
      height: 800,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });
    jest.spyOn(panel, "getBoundingClientRect").mockReturnValue({
      left: 700,
      top: 100,
      right: 940,
      bottom: 500,
      width: 240,
      height: 400,
      x: 700,
      y: 100,
      toJSON: () => ({}),
    });
    const handle = screen.getByTestId("handle");
    fireEvent.pointerDown(handle, {
      pointerId: 1,
      button: 0,
      clientX: 800,
      clientY: 110,
    });
    fireEvent.pointerMove(handle, { pointerId: 1, clientX: 700, clientY: 160 });
    expect(panel.style.transform).toBe("translate3d(-100px, 50px, 0)");
    fireEvent.pointerUp(handle, { pointerId: 1 });
    // Nothing reached the canvas while dragging.
    expect(outer).not.toHaveBeenCalled();
    // After release the panel stays where it is.
    fireEvent.pointerMove(handle, { pointerId: 1, clientX: 0, clientY: 0 });
    expect(panel.style.transform).toBe("translate3d(-100px, 50px, 0)");
  });

  it("leaves inputs untouched", () => {
    render(<Harness />);
    const input = screen.getByTestId("input") as HTMLInputElement;
    fireEvent.change(input, { target: { value: "abc" } });
    expect(input.value).toBe("abc");
  });
});
