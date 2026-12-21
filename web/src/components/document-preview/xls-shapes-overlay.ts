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

import type { XlsDrawingShape } from './xls-shapes';

/**
 * Paints decoded .xls drawing shapes over the x-spreadsheet canvas used by
 * @js-preview/excel. Shapes are absolutely positioned in viewport coordinates
 * computed with x-spreadsheet's own cell geometry, and repositioned every time
 * the sheet redraws (scroll, resize, sheet switch).
 */

interface XsRect {
  left: number;
  top: number;
  width: number;
  height: number;
}

interface XsRange {
  sri: number;
  sci: number;
  eri: number;
  eci: number;
}

interface XsDataLike {
  cols?: { indexWidth?: number };
  rows?: { height?: number };
  /** Screen-space rect of a cell range (scroll applied, header excluded). */
  getRect?: (range: XsRange) => XsRect;
}

interface XsSheetLike {
  data?: XsDataLike;
  table?: { render?: (...args: unknown[]) => unknown };
}

interface XsLike {
  datas?: unknown[];
  sheet?: XsSheetLike;
}

interface ScreenBox {
  left: number;
  top: number;
  width: number;
  height: number;
}

export interface XlsShapeOverlayHandle {
  update: () => void;
  destroy: () => void;
}

/**
 * Compute the polyline waypoints of a connector in screen coordinates.
 *
 * The anchor defines the axis-aligned bounding box of the drawn connector
 * (after rotation). The OOXML preset path is generated in the unrotated
 * shape box, mirrored and rotated, then mapped back onto the anchor box.
 * OfficeArt composes flips after the rotation, which is equivalent to a
 * DrawingML transform using the opposite rotation angle.
 */
export function connectorWaypoints(
  shape: XlsDrawingShape,
  box: ScreenBox,
): Array<[number, number]> {
  const { width, height } = box;
  if (width <= 0 && height <= 0) return [];
  const flipped = shape.flipH || shape.flipV;
  const rotation =
    (((flipped ? -shape.rotation : shape.rotation) % 360) + 360) % 360;
  const quarter = Math.round(rotation) % 360;
  const swapped = quarter === 90 || quarter === 270;
  const localWidth = swapped ? height : width;
  const localHeight = swapped ? width : height;
  let points: Array<[number, number]>;
  if (shape.connectorPreset === 'bent2') {
    // bentConnector2: one elbow, horizontal then vertical.
    points = [
      [0, 0],
      [localWidth, 0],
      [localWidth, localHeight],
    ];
  } else if (shape.connectorPreset === 'bent3') {
    // bentConnector3: two elbows with the middle segment at adjust * width.
    const x1 = localWidth * Math.min(1, Math.max(0, shape.adjust));
    points = [
      [0, 0],
      [x1, 0],
      [x1, localHeight],
      [localWidth, localHeight],
    ];
  } else {
    // straightConnector1
    points = [
      [0, 0],
      [localWidth, localHeight],
    ];
  }
  if (shape.flipH) points = points.map(([x, y]) => [localWidth - x, y]);
  if (shape.flipV) points = points.map(([x, y]) => [x, localHeight - y]);

  const radians = (rotation * Math.PI) / 180;
  const cos = Math.cos(radians);
  const sin = Math.sin(radians);
  const cx = localWidth / 2;
  const cy = localHeight / 2;
  const transformed = points.map(([x, y]) => {
    const dx = x - cx;
    const dy = y - cy;
    return [cx + dx * cos - dy * sin, cy + dx * sin + dy * cos] as [
      number,
      number,
    ];
  });
  const xs = transformed.map((p) => p[0]);
  const ys = transformed.map((p) => p[1]);
  const minX = Math.min(...xs);
  const maxX = Math.max(...xs);
  const minY = Math.min(...ys);
  const maxY = Math.max(...ys);
  const tx = box.left + (width - (maxX - minX)) / 2 - minX;
  const ty = box.top + (height - (maxY - minY)) / 2 - minY;
  return transformed.map(([x, y]) => [x + tx, y + ty]);
}

const SVG_NS = 'http://www.w3.org/2000/svg';

let overlayCounter = 0;

const SHAPE_POINTS: Partial<Record<XlsDrawingShape['geometry'], string>> = {
  diamond: '50,0 100,50 50,100 0,50',
  hexagon: '18,0 82,0 100,50 82,100 18,100 0,50',
  parallelogram: '22,0 100,0 78,100 0,100',
};

const LABEL_STYLE =
  'position:relative;z-index:1;display:block;width:100%;padding:0 1px;' +
  'font:10px/1.15 Arial,"Microsoft YaHei","PingFang SC",sans-serif;' +
  'color:#111111;text-align:center;white-space:pre-wrap;word-break:break-all;';

function createSvgElement<K extends keyof SVGElementTagNameMap>(
  name: K,
): SVGElementTagNameMap[K] {
  return document.createElementNS(SVG_NS, name);
}

function buildArrowMarker(id: string, start: boolean) {
  const marker = createSvgElement('marker');
  marker.setAttribute('id', id);
  marker.setAttribute('viewBox', '0 0 10 10');
  marker.setAttribute('refX', '9');
  marker.setAttribute('refY', '5');
  marker.setAttribute('markerWidth', '6');
  marker.setAttribute('markerHeight', '6');
  marker.setAttribute('orient', start ? 'auto-start-reverse' : 'auto');
  const path = createSvgElement('path');
  path.setAttribute('d', 'M0,0 L10,5 L0,10 z');
  path.setAttribute('fill', '#1f1f1f');
  marker.appendChild(path);
  return marker;
}

function buildShapeElement(shape: XlsDrawingShape) {
  const el = document.createElement('div');
  el.style.cssText =
    'position:absolute;display:flex;align-items:center;justify-content:center;' +
    'box-sizing:border-box;overflow:hidden;pointer-events:none;';
  const label = document.createElement('span');
  label.style.cssText = LABEL_STYLE;
  label.textContent = shape.text;

  const isPlainRect = shape.geometry === 'rect' && !shape.textBox;
  if (isPlainRect) {
    el.style.border = `1px solid ${shape.strokeColor}`;
    el.style.backgroundColor = shape.filled ? shape.fillColor : 'transparent';
  } else if (!shape.textBox) {
    const svg = createSvgElement('svg');
    svg.setAttribute('viewBox', '0 0 100 100');
    svg.setAttribute('preserveAspectRatio', 'none');
    svg.style.cssText =
      'position:absolute;inset:0;width:100%;height:100%;overflow:visible;pointer-events:none;';
    let stroked: SVGGeometryElement;
    if (shape.geometry === 'ellipse') {
      const ellipse = createSvgElement('ellipse');
      ellipse.setAttribute('cx', '50');
      ellipse.setAttribute('cy', '50');
      ellipse.setAttribute('rx', '49');
      ellipse.setAttribute('ry', '49');
      stroked = ellipse;
    } else if (shape.geometry === 'predefinedProcess') {
      const group = createSvgElement('g');
      const rect = createSvgElement('rect');
      rect.setAttribute('x', '0.5');
      rect.setAttribute('y', '0.5');
      rect.setAttribute('width', '99');
      rect.setAttribute('height', '99');
      const left = createSvgElement('line');
      left.setAttribute('x1', '12');
      left.setAttribute('y1', '0');
      left.setAttribute('x2', '12');
      left.setAttribute('y2', '100');
      const right = createSvgElement('line');
      right.setAttribute('x1', '88');
      right.setAttribute('y1', '0');
      right.setAttribute('x2', '88');
      right.setAttribute('y2', '100');
      group.append(rect, left, right);
      stroked = group as unknown as SVGGeometryElement;
    } else {
      const polygon = createSvgElement('polygon');
      polygon.setAttribute(
        'points',
        SHAPE_POINTS[shape.geometry] ?? '0,0 100,0 100,100 0,100',
      );
      stroked = polygon;
    }
    stroked.setAttribute('fill', shape.filled ? shape.fillColor : 'none');
    stroked.setAttribute('stroke', shape.strokeColor);
    stroked.setAttribute('stroke-width', '1');
    if (shape.geometry !== 'predefinedProcess') {
      stroked.setAttribute('vector-effect', 'non-scaling-stroke');
    } else {
      Array.from(stroked.children).forEach((child) =>
        child.setAttribute('vector-effect', 'non-scaling-stroke'),
      );
    }
    svg.appendChild(stroked);
    el.appendChild(svg);
  }
  if (shape.text) el.appendChild(label);
  return el;
}

export function mountXlsShapeOverlay(
  container: HTMLElement,
  xsValue: unknown,
  shapes: XlsDrawingShape[],
): XlsShapeOverlayHandle | null {
  if (!shapes.length) return null;
  const xs = xsValue as XsLike | undefined;
  const sheetEl = container.querySelector<HTMLElement>('.x-spreadsheet-sheet');
  if (!xs?.sheet || !sheetEl) return null;

  const uid = ++overlayCounter;
  const root = document.createElement('div');
  root.setAttribute('aria-hidden', 'true');
  root.style.cssText =
    'position:absolute;inset:0;overflow:hidden;pointer-events:none;z-index:1;';

  const connectorSvg = createSvgElement('svg');
  connectorSvg.style.cssText =
    'position:absolute;inset:0;width:100%;height:100%;overflow:visible;pointer-events:none;';
  const defs = createSvgElement('defs');
  const endMarkerId = `xls-shape-arrow-end-${uid}`;
  const startMarkerId = `xls-shape-arrow-start-${uid}`;
  defs.append(
    buildArrowMarker(endMarkerId, false),
    buildArrowMarker(startMarkerId, true),
  );
  connectorSvg.appendChild(defs);
  root.appendChild(connectorSvg);
  sheetEl.appendChild(root);

  let currentSheet = -1;
  let items: Array<{
    shape: XlsDrawingShape;
    path?: SVGPathElement;
    box?: HTMLDivElement;
  }> = [];

  const rebuild = (sheetIndex: number) => {
    currentSheet = sheetIndex;
    for (const item of items) {
      if (item.path) item.path.remove();
      if (item.box) item.box.remove();
    }
    items = [];
    const sheetShapes = shapes.filter((s) => s.sheetIndex === sheetIndex);
    root.style.display = sheetShapes.length ? '' : 'none';
    for (const shape of sheetShapes) {
      if (shape.connector) {
        const path = createSvgElement('path');
        path.setAttribute('fill', 'none');
        path.setAttribute('stroke', shape.strokeColor);
        path.setAttribute('stroke-width', String(shape.lineWidth));
        path.setAttribute('stroke-linejoin', 'round');
        if (shape.endArrow) {
          path.setAttribute('marker-end', `url(#${endMarkerId})`);
        }
        if (shape.startArrow) {
          path.setAttribute('marker-start', `url(#${startMarkerId})`);
        }
        connectorSvg.appendChild(path);
        items.push({ shape, path });
      } else {
        const box = buildShapeElement(shape);
        root.appendChild(box);
        items.push({ shape, box });
      }
    }
  };

  const update = () => {
    const sheet = xs.sheet;
    const data = sheet?.data;
    if (!sheet || !data || typeof data.getRect !== 'function') return;
    const datas = xs.datas;
    const rawIndex = Array.isArray(datas) ? datas.indexOf(data) : 0;
    const sheetIndex = rawIndex >= 0 ? rawIndex : 0;
    if (sheetIndex !== currentSheet) rebuild(sheetIndex);
    if (!items.length) return;

    const getRect = data.getRect.bind(data);
    const offsetX = data.cols?.indexWidth ?? 0;
    const offsetY = data.rows?.height ?? 0;
    for (const { shape, path, box } of items) {
      const a = shape.anchor;
      const first = getRect({
        sri: a.row1,
        sci: a.col1,
        eri: a.row1,
        eci: a.col1,
      });
      const second = getRect({
        sri: a.row2,
        sci: a.col2,
        eri: a.row2,
        eci: a.col2,
      });
      const x1 = offsetX + first.left + (first.width * a.dx1) / 1024;
      const y1 = offsetY + first.top + (first.height * a.dy1) / 256;
      const x2 = offsetX + second.left + (second.width * a.dx2) / 1024;
      const y2 = offsetY + second.top + (second.height * a.dy2) / 256;
      const bounds: ScreenBox = {
        left: Math.min(x1, x2),
        top: Math.min(y1, y2),
        width: Math.abs(x2 - x1),
        height: Math.abs(y2 - y1),
      };

      if (path) {
        const waypoints = connectorWaypoints(shape, bounds);
        path.setAttribute(
          'd',
          waypoints
            .map(
              ([x, y], index) =>
                `${index === 0 ? 'M' : 'L'}${x.toFixed(2)},${y.toFixed(2)}`,
            )
            .join(' '),
        );
      } else if (box) {
        box.style.left = `${bounds.left}px`;
        box.style.top = `${bounds.top}px`;
        box.style.width = `${bounds.width}px`;
        box.style.height = `${bounds.height}px`;
      }
    }
  };

  // Patch the sheet's table renderer so every redraw (scroll, resize, sheet
  // switch) repositions the overlay together with the canvas.
  let patchedTable: XsSheetLike['table'];
  let originalRender: ((...args: unknown[]) => unknown) | undefined;
  const patchRenderer = () => {
    const table = xs.sheet?.table;
    if (!table || typeof table.render !== 'function') return;
    if (patchedTable === table) return;
    patchedTable = table;
    originalRender = table.render;
    const previous = originalRender;
    table.render = function patchedRender(this: unknown, ...args: unknown[]) {
      const result = previous.apply(this, args);
      try {
        update();
      } catch {
        // Overlay positioning must never break spreadsheet rendering.
      }
      return result;
    };
  };

  patchRenderer();
  update();

  return {
    update,
    destroy: () => {
      if (patchedTable && originalRender) {
        patchedTable.render = originalRender;
      }
      patchedTable = undefined;
      originalRender = undefined;
      root.remove();
      items = [];
    },
  };
}
