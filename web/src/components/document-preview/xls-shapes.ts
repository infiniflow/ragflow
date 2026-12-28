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

import * as XLSX from 'xlsx';

/**
 * Legacy .xls workbooks store flowcharts and other floating shapes outside the
 * cell grid: MSODRAWING records carry OfficeArt (Escher) shape data, OBJ
 * records describe the linked object, and TXO/CONTINUE records carry text box
 * contents. The .xls -> .xlsx conversion inside @js-preview/excel goes through
 * SheetJS, which keeps cells only, so these shapes disappear from the preview.
 * This module decodes the drawing layer from the original BIFF8 stream so the
 * preview can paint it on top of the rendered grid.
 */

export interface XlsShapeAnchor {
  col1: number;
  dx1: number;
  row1: number;
  dy1: number;
  col2: number;
  dx2: number;
  row2: number;
  dy2: number;
}

export type XlsShapeGeometry =
  | 'rect'
  | 'diamond'
  | 'hexagon'
  | 'parallelogram'
  | 'predefinedProcess'
  | 'ellipse';

export type XlsConnectorPreset = 'straight' | 'bent2' | 'bent3';

export interface XlsDrawingShape {
  sheetIndex: number;
  geometry: XlsShapeGeometry;
  connector: boolean;
  connectorPreset: XlsConnectorPreset;
  anchor: XlsShapeAnchor;
  text: string;
  filled: boolean;
  fillColor: string;
  strokeColor: string;
  textBox: boolean;
  startArrow: boolean;
  endArrow: boolean;
  flipH: boolean;
  flipV: boolean;
  /** Rotation in degrees (clockwise). */
  rotation: number;
  /** Elbow offset for bentConnector3, as a fraction of the bounding box. */
  adjust: number;
  lineWidth: number;
}

interface BiffRecord {
  type: number;
  body: Uint8Array;
}

const BOF = 0x0809;
const EOF = 0x000a;
const MSODRAWING = 0x00ec;
const CONTINUE = 0x003c;
const OBJ = 0x005d;
const TXO = 0x01b6;
const WORKSHEET_SUBSTREAM = 0x0010;

const SHAPE_FOPT = 0xf00b;
const SHAPE_FSP = 0xf00a;
const SHAPE_CLIENT_ANCHOR = 0xf010;
const SHAPE_CLIENT_TEXTBOX = 0xf00d;
const ART_CONTAINER_TYPES = new Set([0xf002, 0xf003, 0xf005]);
const ART_SHAPE_CONTAINER = 0xf004;

const FSP_FLAG_DELETED = 0x0008;
const FSP_FLAG_FLIP_H = 0x0040;
const FSP_FLAG_FLIP_V = 0x0080;
const FSP_FLAG_CONNECTOR = 0x0100;

const FOPT_ROTATION = 0x0004;
const FOPT_FILLED = 0x0087;
const FOPT_FILL_COLOR = 0x0181;
const FOPT_ADJUST = 0x0147;
const FOPT_LINE_WIDTH = 0x01cb;
const FOPT_START_ARROW = 0x01d0;
const FOPT_END_ARROW = 0x01d1;

const MAX_ART_DEPTH = 16;
const MAX_SHAPES_PER_SHEET = 4096;
const MAX_LABEL_CHARS = 1024;

const CONNECTOR_TYPES = new Set([20, 32, 33, 34]);
// FOpt stores rotation in 16.16 fixed-point degrees. The elbow adjustment for
// bentConnector3 is stored as 21600 units per 100000th of the box width.
const ROTATION_FRACTION_DIVISOR = 65536;
const ADJUST_UNITS = 21600;

const u16 = (b: Uint8Array, o: number) => b[o] | (b[o + 1] << 8);
const u32 = (b: Uint8Array, o: number) =>
  (b[o] | (b[o + 1] << 8) | (b[o + 2] << 16) | (b[o + 3] << 24)) >>> 0;

function readRecords(stream: Uint8Array): BiffRecord[] {
  const records: BiffRecord[] = [];
  let offset = 0;
  while (offset + 4 <= stream.length) {
    const type = u16(stream, offset);
    const size = u16(stream, offset + 2);
    const start = offset + 4;
    const end = start + size;
    if (end > stream.length) break;
    records.push({ type, body: stream.subarray(start, end) });
    offset = end;
  }
  return records;
}

function decodeTXOText(
  records: BiffRecord[],
  txoIndex: number,
  count: number,
): { text: string; nextIndex: number } {
  const limit = Math.min(count, MAX_LABEL_CHARS * 2);
  const codes: number[] = [];
  let remaining = limit;
  let index = txoIndex;
  while (
    remaining > 0 &&
    index + 1 < records.length &&
    records[index + 1].type === CONTINUE
  ) {
    index += 1;
    const payload = records[index].body;
    if (payload.length < 1) break;
    const highByte = (payload[0] & 1) !== 0;
    if (highByte) {
      const available = Math.min(
        remaining,
        Math.floor((payload.length - 1) / 2),
      );
      for (let k = 0; k < available; k++) {
        codes.push(u16(payload, 1 + k * 2));
      }
      remaining -= available;
    } else {
      const available = Math.min(remaining, payload.length - 1);
      for (let k = 0; k < available; k++) {
        codes.push(payload[1 + k]);
      }
      remaining -= available;
    }
  }
  let text = '';
  for (const code of codes) text += String.fromCharCode(code);
  return { text: text.trim(), nextIndex: index };
}

function readAnchor(stream: Uint8Array, offset: number): XlsShapeAnchor {
  return {
    col1: u16(stream, offset + 2),
    dx1: u16(stream, offset + 4),
    row1: u16(stream, offset + 6),
    dy1: u16(stream, offset + 8),
    col2: u16(stream, offset + 10),
    dx2: u16(stream, offset + 12),
    row2: u16(stream, offset + 14),
    dy2: u16(stream, offset + 16),
  };
}

// OfficeArt stores colors as 0x00BBGGRR (Windows COLORREF byte order).
function escherColor(value: number): string {
  const r = value & 0xff;
  const g = (value >> 8) & 0xff;
  const b = (value >> 16) & 0xff;
  return `#${[r, g, b].map((c) => c.toString(16).padStart(2, '0')).join('')}`;
}

function geometryForShapeType(shapeType: number): XlsShapeGeometry {
  switch (shapeType) {
    case 3:
      return 'ellipse';
    case 4:
    case 110:
      return 'diamond';
    case 111:
      return 'parallelogram';
    case 112:
      return 'predefinedProcess';
    case 117:
      return 'hexagon';
    default:
      return 'rect';
  }
}

// MSOSPT 32/33/34 are straightConnector1 / bentConnector2 / bentConnector3.
function connectorPresetForShapeType(shapeType: number): XlsConnectorPreset {
  if (shapeType === 33) return 'bent2';
  if (shapeType === 34) return 'bent3';
  return 'straight';
}

interface WorksheetDrawingState {
  chunks: Uint8Array[];
  length: number;
  events: Map<number, ShapeEvent>;
}

interface ShapeEvent {
  objectType?: number;
  text?: string;
}

function readArtShape(
  stream: Uint8Array,
  start: number,
  end: number,
  sheetIndex: number,
  events: Map<number, ShapeEvent>,
): XlsDrawingShape | null {
  let hasFsp = false;
  let flags = 0;
  let shapeType = 0;
  let anchor: XlsShapeAnchor | null = null;
  let text = '';
  let filled = false;
  let fillColor = '#ffffff';
  let startArrow = false;
  let endArrow = false;
  let lineWidthEmu = 0;
  let rotationRaw = 0;
  let adjustRaw: number | null = null;

  let offset = start;
  while (offset + 8 <= end) {
    const verInst = u16(stream, offset);
    const type = u16(stream, offset + 2);
    const length = u32(stream, offset + 4);
    const bodyStart = offset + 8;
    const bodyEnd = bodyStart + length;
    if (bodyEnd > end) break;
    const instance = verInst >> 4;
    if (type === SHAPE_FSP) {
      if (length >= 8) {
        hasFsp = true;
        flags = u32(stream, bodyStart + 4);
        shapeType = instance;
      }
    } else if (type === SHAPE_FOPT) {
      const count = Math.min(instance, Math.floor(length / 6));
      for (let k = 0; k < count; k++) {
        const entry = bodyStart + k * 6;
        const id = u16(stream, entry);
        const value = u32(stream, entry + 2);
        if (id === FOPT_FILLED) filled = value !== 0;
        else if (id === FOPT_FILL_COLOR) fillColor = escherColor(value);
        else if (id === FOPT_LINE_WIDTH) lineWidthEmu = value;
        else if (id === FOPT_START_ARROW) startArrow = value !== 0;
        else if (id === FOPT_END_ARROW) endArrow = value !== 0;
        else if (id === FOPT_ROTATION) rotationRaw = value | 0;
        else if (id === FOPT_ADJUST) adjustRaw = value | 0;
      }
    } else if (type === SHAPE_CLIENT_ANCHOR) {
      if (length >= 18) anchor = readAnchor(stream, bodyStart);
    } else if (type === SHAPE_CLIENT_TEXTBOX) {
      text = events.get(bodyEnd)?.text ?? '';
    }
    offset = bodyEnd;
  }

  if (!hasFsp || !anchor || (flags & FSP_FLAG_DELETED) !== 0) return null;
  const connector =
    (flags & FSP_FLAG_CONNECTOR) !== 0 || CONNECTOR_TYPES.has(shapeType);
  const rotation = rotationRaw / ROTATION_FRACTION_DIVISOR;
  const adjust =
    adjustRaw === null
      ? 0.5
      : Math.min(1, Math.max(0, adjustRaw / ADJUST_UNITS));
  return {
    sheetIndex,
    geometry: geometryForShapeType(shapeType),
    connector,
    connectorPreset: connectorPresetForShapeType(shapeType),
    anchor,
    text,
    filled,
    fillColor,
    strokeColor: '#1f1f1f',
    textBox: shapeType === 202,
    startArrow,
    endArrow,
    flipH: (flags & FSP_FLAG_FLIP_H) !== 0,
    flipV: (flags & FSP_FLAG_FLIP_V) !== 0,
    rotation: ((rotation % 360) + 360) % 360,
    adjust,
    // OfficeArt line widths are in EMUs (9525 EMU per CSS pixel).
    lineWidth:
      lineWidthEmu > 0 ? Math.min(4, Math.max(1, lineWidthEmu / 9525)) : 1,
  };
}

function collectSheetShapes(
  sheetIndex: number,
  state: WorksheetDrawingState,
): XlsDrawingShape[] {
  const stream = new Uint8Array(state.length);
  let cursor = 0;
  for (const chunk of state.chunks) {
    stream.set(chunk, cursor);
    cursor += chunk.length;
  }
  const shapes: XlsDrawingShape[] = [];
  const walk = (start: number, end: number, depth: number) => {
    if (depth > MAX_ART_DEPTH) return;
    let offset = start;
    while (offset + 8 <= end && shapes.length < MAX_SHAPES_PER_SHEET) {
      const type = u16(stream, offset + 2);
      const length = u32(stream, offset + 4);
      const bodyStart = offset + 8;
      const bodyEnd = bodyStart + length;
      if (bodyEnd > end) break;
      if (ART_CONTAINER_TYPES.has(type)) {
        walk(bodyStart, bodyEnd, depth + 1);
      } else if (type === ART_SHAPE_CONTAINER) {
        const shape = readArtShape(
          stream,
          bodyStart,
          bodyEnd,
          sheetIndex,
          state.events,
        );
        if (shape) shapes.push(shape);
      }
      offset = bodyEnd;
    }
  };
  walk(0, stream.length, 0);
  return shapes;
}

function toBytes(content: unknown): Uint8Array | null {
  if (content instanceof Uint8Array) return content;
  if (content instanceof ArrayBuffer) return new Uint8Array(content);
  if (ArrayBuffer.isView(content)) {
    return new Uint8Array(
      content.buffer,
      content.byteOffset,
      content.byteLength,
    );
  }
  if (Array.isArray(content)) return Uint8Array.from(content as number[]);
  return null;
}

function parseWorkbookShapes(buffer: ArrayBuffer): XlsDrawingShape[] {
  const bytes = new Uint8Array(buffer);
  // OLE2/CFB signature; .xlsx is a ZIP archive and has no BIFF drawing stream.
  if (
    bytes.length < 8 ||
    bytes[0] !== 0xd0 ||
    bytes[1] !== 0xcf ||
    bytes[2] !== 0x11 ||
    bytes[3] !== 0xe0
  ) {
    return [];
  }
  const cfb = XLSX.CFB.read(bytes, { type: 'array' });
  const entry = XLSX.CFB.find(cfb, 'Workbook');
  const stream = entry?.content ? toBytes(entry.content) : null;
  if (!stream) return [];

  const records = readRecords(stream);
  const shapes: XlsDrawingShape[] = [];
  let depth = 0;
  let worksheetIndex = -1;
  let state: WorksheetDrawingState | null = null;

  for (let i = 0; i < records.length; i++) {
    const record = records[i];
    if (record.type === BOF) {
      if (depth === 0) {
        const dt = record.body.length >= 4 ? u16(record.body, 2) : 0;
        if (dt === WORKSHEET_SUBSTREAM) {
          worksheetIndex += 1;
          state = { chunks: [], length: 0, events: new Map() };
        } else {
          state = null;
        }
      }
      depth += 1;
      continue;
    }
    if (record.type === EOF) {
      depth -= 1;
      if (depth <= 0) {
        if (state) shapes.push(...collectSheetShapes(worksheetIndex, state));
        state = null;
        depth = 0;
      }
      continue;
    }
    if (depth !== 1 || !state) continue;

    if (record.type === MSODRAWING) {
      state.chunks.push(record.body);
      state.length += record.body.length;
      while (i + 1 < records.length && records[i + 1].type === CONTINUE) {
        i += 1;
        state.chunks.push(records[i].body);
        state.length += records[i].body.length;
      }
    } else if (record.type === OBJ) {
      if (
        state.length > 0 &&
        record.body.length >= 6 &&
        u16(record.body, 0) === 0x0015
      ) {
        const event = state.events.get(state.length) ?? {};
        event.objectType = u16(record.body, 4);
        state.events.set(state.length, event);
      }
    } else if (record.type === TXO) {
      if (state.length > 0 && record.body.length >= 18) {
        const count = u16(record.body, 10);
        const decoded = decodeTXOText(records, i, count);
        i = decoded.nextIndex;
        const event = state.events.get(state.length) ?? {};
        event.text = decoded.text;
        state.events.set(state.length, event);
      }
    }
  }
  return shapes;
}

/**
 * Decode floating shapes (flowchart boxes, text labels, connector lines) from
 * a legacy BIFF8 .xls file. Returns an empty list for other formats or when
 * the drawing stream cannot be decoded.
 */
export function parseXlsDrawingShapes(buffer: ArrayBuffer): XlsDrawingShape[] {
  if (!buffer || buffer.byteLength === 0) return [];
  try {
    return parseWorkbookShapes(buffer);
  } catch {
    return [];
  }
}
