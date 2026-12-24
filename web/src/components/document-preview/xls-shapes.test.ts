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
import { parseXlsDrawingShapes, type XlsDrawingShape } from './xls-shapes';
import { connectorWaypoints } from './xls-shapes-overlay';

const le16 = (value: number) => Uint8Array.from([value & 0xff, value >> 8]);
const le32 = (value: number) =>
  Uint8Array.from([
    value & 0xff,
    (value >>> 8) & 0xff,
    (value >>> 16) & 0xff,
    (value >>> 24) & 0xff,
  ]);
const bytes = (...parts: (Uint8Array | number[])[]) =>
  Uint8Array.from(parts.flatMap((part) => Array.from(part)));

const biff = (type: number, body: Uint8Array | number[]) =>
  bytes(le16(type), le16(body.length), body);

const art = (
  type: number,
  body: Uint8Array | number[],
  options: { instance?: number; version?: number } = {},
) =>
  bytes(
    le16((((options.instance ?? 0) << 4) | (options.version ?? 0)) & 0xffff),
    le16(type),
    le32(body.length),
    body,
  );

const anchorBody = (values: number[]) =>
  bytes(
    le16(0),
    values.flatMap((value) => Array.from(le16(value))),
  );

const fsp = (shapeType: number, spid: number, flags: number) =>
  art(0xf00a, bytes(le32(spid), le32(flags)), {
    instance: shapeType,
    version: 2,
  });

const fopt = (entries: Array<[number, number]>) =>
  art(
    0xf00b,
    bytes(...entries.flatMap(([id, value]) => [le16(id), le32(value)])),
    { instance: entries.length, version: 3 },
  );

const utf16 = (text: string) => {
  const out: number[] = [];
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i);
    out.push(code & 0xff, code >> 8);
  }
  return Uint8Array.from(out);
};

function buildWorkbook(buffer: Uint8Array) {
  const cfb = XLSX.CFB.utils.cfb_new();
  XLSX.CFB.utils.cfb_add(cfb, 'Workbook', buffer);
  const out = XLSX.CFB.write(cfb, { type: 'array' });
  const view = out as unknown as Uint8Array;
  return view.buffer.slice(
    view.byteOffset,
    view.byteOffset + view.byteLength,
  ) as ArrayBuffer;
}

function buildDrawingsWorkbook() {
  const bofGlobals = biff(0x0809, bytes(le16(0x0600), le16(0x0005)));
  const bofSheet = biff(0x0809, bytes(le16(0x0600), le16(0x0010)));
  const eof = biff(0x000a, []);

  const boxCore = bytes(
    fsp(1, 0x4b07, 0x0a00),
    fopt([
      [0x0087, 1],
      [0x0181, 0x00ffffff],
    ]),
    art(0xf010, anchorBody([1, 232, 30, 85, 1, 690, 32, 6])),
    art(0xf011, []),
  );
  const textboxRecord = art(0xf00d, []);
  const boxContainer = art(0xf004, bytes(boxCore, textboxRecord), {
    version: 0xf,
  });
  const connectorContainer = art(
    0xf004,
    bytes(
      fsp(34, 0x4b08, 0x0b40),
      fopt([
        [0x0004, 5898240],
        [0x0147, 32400],
        [0x01d1, 1],
      ]),
      art(0xf010, anchorBody([1, 263, 48, 128, 1, 464, 51, 0])),
      art(0xf011, []),
    ),
    { version: 0xf },
  );
  const dgRecord = art(0xf008, new Array(8).fill(0), {
    instance: 1,
    version: 0,
  });
  const group = art(0xf003, bytes(boxContainer, connectorContainer), {
    version: 0xf,
  });
  const stream = art(0xf002, bytes(dgRecord, group), { version: 0xf });

  const splitAfterCore = 8 + 16 + 8 + 8 + boxCore.length;
  const splitAfterTextbox = splitAfterCore + textboxRecord.length;

  const label = '测试标签';
  const txo = biff(
    0x01b6,
    bytes(
      le16(0),
      le16(0),
      [0, 0, 0, 0, 0, 0],
      le16(label.length),
      le16(0),
      le16(0),
      le16(0),
    ),
  );
  const continueRecord = biff(0x003c, bytes([1], utf16(label)));
  const obj = biff(0x005d, bytes(le16(0x0015), le16(0x0012), le16(0x0002)));

  return buildWorkbook(
    bytes(
      bofGlobals,
      eof,
      bofSheet,
      biff(0x00ec, stream.subarray(0, splitAfterCore)),
      obj,
      biff(0x00ec, stream.subarray(splitAfterCore, splitAfterTextbox)),
      txo,
      continueRecord,
      biff(0x00ec, stream.subarray(splitAfterTextbox)),
      eof,
    ),
  );
}

describe('parseXlsDrawingShapes', () => {
  it('decodes text boxes, connectors and their anchors from BIFF drawings', () => {
    const shapes = parseXlsDrawingShapes(buildDrawingsWorkbook());
    expect(shapes).toHaveLength(2);

    const [box, connector] = shapes;
    expect(box).toMatchObject({
      sheetIndex: 0,
      geometry: 'rect',
      connector: false,
      text: '测试标签',
      filled: true,
      fillColor: '#ffffff',
      anchor: {
        col1: 1,
        dx1: 232,
        row1: 30,
        dy1: 85,
        col2: 1,
        dx2: 690,
        row2: 32,
        dy2: 6,
      },
    });
    expect(connector).toMatchObject({
      sheetIndex: 0,
      connector: true,
      connectorPreset: 'bent3',
      flipH: true,
      flipV: false,
      rotation: 90,
      adjust: 1,
      endArrow: true,
      startArrow: false,
    });
  });

  it('ignores non-xls buffers', () => {
    const zip = Uint8Array.from([0x50, 0x4b, 0x03, 0x04, 0, 0, 0, 0]);
    expect(parseXlsDrawingShapes(zip.buffer)).toEqual([]);
    expect(parseXlsDrawingShapes(new ArrayBuffer(0))).toEqual([]);
  });
});

describe('connectorWaypoints', () => {
  const baseShape = (overrides: Partial<XlsDrawingShape>) =>
    ({
      sheetIndex: 0,
      geometry: 'rect',
      connector: true,
      connectorPreset: 'straight',
      anchor: {
        col1: 0,
        dx1: 0,
        row1: 0,
        dy1: 0,
        col2: 0,
        dx2: 0,
        row2: 0,
        dy2: 0,
      },
      text: '',
      filled: false,
      fillColor: '#ffffff',
      strokeColor: '#000000',
      textBox: false,
      startArrow: false,
      endArrow: true,
      flipH: false,
      flipV: false,
      rotation: 0,
      adjust: 0.5,
      lineWidth: 1,
      ...overrides,
    }) as XlsDrawingShape;
  const box = { left: 100, top: 200, width: 40, height: 60 };

  it('draws a straight connector corner to corner', () => {
    expect(connectorWaypoints(baseShape({}), box)).toEqual([
      [100, 200],
      [140, 260],
    ]);
  });

  it('mirrors the straight connector for flips', () => {
    expect(connectorWaypoints(baseShape({ flipH: true }), box)).toEqual([
      [140, 200],
      [100, 260],
    ]);
  });

  it('draws bentConnector2 as horizontal then vertical elbow', () => {
    expect(
      connectorWaypoints(baseShape({ connectorPreset: 'bent2' }), box),
    ).toEqual([
      [100, 200],
      [140, 200],
      [140, 260],
    ]);
  });

  it('places the bentConnector3 bend at adjust * width', () => {
    expect(
      connectorWaypoints(
        baseShape({ connectorPreset: 'bent3', adjust: 0.25 }),
        box,
      ),
    ).toEqual([
      [100, 200],
      [110, 200],
      [110, 260],
      [140, 260],
    ]);
  });

  it('applies flips after rotation for bentConnector3', () => {
    // OfficeArt flipH + 90deg equals DrawingML flipH + 270deg: the anchor box
    // swaps the local box axes and the path runs top-left to bottom-right
    // mirrored horizontally.
    const points = connectorWaypoints(
      baseShape({
        connectorPreset: 'bent3',
        rotation: 90,
        flipH: true,
      }),
      box,
    );
    expect(points).toEqual([
      [100, 200],
      [100, 230],
      [140, 230],
      [140, 260],
    ]);
  });
});
