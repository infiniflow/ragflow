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

import type { OoxmlPackage } from '@extend-ai/react-docx';

const W = 'http://schemas.openxmlformats.org/wordprocessingml/2006/main';
const V = 'urn:schemas-microsoft-com:vml';
const O = 'urn:schemas-microsoft-com:office:office';
const R = 'http://schemas.openxmlformats.org/officeDocument/2006/relationships';
const WP =
  'http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing';
const A = 'http://schemas.openxmlformats.org/drawingml/2006/main';
const PIC = 'http://schemas.openxmlformats.org/drawingml/2006/picture';
const REL = 'http://schemas.openxmlformats.org/package/2006/relationships';
const CT = 'http://schemas.openxmlformats.org/package/2006/content-types';
const SVG = 'http://www.w3.org/2000/svg';
const WPG = 'http://schemas.microsoft.com/office/word/2010/wordprocessingGroup';
const MC = 'http://schemas.openxmlformats.org/markup-compatibility/2006';

function parseXml(content: string) {
  const doc = new DOMParser().parseFromString(content, 'application/xml');
  return doc.getElementsByTagName('parsererror').length ? undefined : doc;
}

function lengthPx(value: string | undefined) {
  if (!value) return 0;
  const match = value
    .trim()
    .match(/^(-?(?:\d+\.?\d*|\.\d+))(pt|px|in|cm|mm)?$/);
  if (!match) return NaN;
  const factors: Record<string, number> = {
    px: 1,
    pt: 96 / 72,
    in: 96,
    cm: 96 / 2.54,
    mm: 96 / 25.4,
  };
  return Number(match[1]) * factors[match[2] || 'px'];
}

function element(
  doc: Document,
  ns: string,
  name: string,
  attributes: Record<string, string | number> = {},
) {
  const node = doc.createElementNS(ns, name);
  for (const [key, value] of Object.entries(attributes)) {
    node.setAttribute(key, String(value));
  }
  return node;
}

function color(value: string | null, fallback: string) {
  return value && /^(#[\da-f]{3,8}|[a-z]+)$/i.test(value) ? value : fallback;
}

function renderShape(
  shape: Element,
  width: number,
  height: number,
  font: number,
) {
  const doc = document.implementation.createDocument(SVG, 'svg');
  const root = doc.documentElement;
  root.setAttribute('width', String(width));
  root.setAttribute('height', String(height));
  root.setAttribute('viewBox', `0 0 ${width} ${height}`);
  const arrow = shape.localName === 'shape';
  const outline = element(doc, SVG, arrow ? 'polygon' : 'rect', {
    fill:
      shape.getAttribute('filled') === 'f'
        ? 'none'
        : color(shape.getAttribute('fillcolor'), 'white'),
    stroke:
      shape.getAttribute('stroked') === 'f'
        ? 'none'
        : color(shape.getAttribute('strokecolor'), 'black'),
    'stroke-width':
      lengthPx(shape.getAttribute('strokeweight') || '0.75pt') || 1,
  });
  if (arrow) {
    const head = Math.min(width / 4, height / 2);
    outline.setAttribute(
      'points',
      `0,${height / 4} ${width - head},${height / 4} ${width - head},0 ${width},${height / 2} ${width - head},${height} ${width - head},${(height * 3) / 4} 0,${(height * 3) / 4}`,
    );
  } else {
    outline.setAttribute('x', '0.5');
    outline.setAttribute('y', '0.5');
    outline.setAttribute('width', String(width - 1));
    outline.setAttribute('height', String(height - 1));
    const arc = shape.getAttribute('arcsize') || '0.2';
    const fraction = Number.parseFloat(arc) / (arc.endsWith('%') ? 100 : 1);
    outline.setAttribute(
      'rx',
      String(
        shape.localName === 'roundrect'
          ? Math.min(width, height) *
              (Number.isFinite(fraction) ? fraction : 0.2)
          : 0,
      ),
    );
  }
  root.append(outline);
  const paragraphs = [...shape.getElementsByTagNameNS(W, 'p')];
  const inset = (
    shape.getElementsByTagNameNS(V, 'textbox')[0]?.getAttribute('inset') ||
    '7.2pt,3.6pt,7.2pt,3.6pt'
  )
    .split(',')
    .map(lengthPx);
  let y = arrow ? (height - paragraphs.length * font * 1.5) / 2 : inset[1];
  for (const paragraph of paragraphs) {
    const size = paragraph.getElementsByTagNameNS(W, 'sz')[0];
    const fontPx = Number(size?.getAttributeNS(W, 'val')) / 2 / 0.75 || font;
    const text = element(doc, SVG, 'text', {
      x: inset[0] || 0,
      y: y + fontPx,
      fill: color(
        paragraph
          .getElementsByTagNameNS(W, 'color')[0]
          ?.getAttributeNS(W, 'val')
          ? `#${paragraph.getElementsByTagNameNS(W, 'color')[0].getAttributeNS(W, 'val')}`
          : null,
        'black',
      ),
      'font-size': fontPx,
      'font-family': 'Arial, "Microsoft YaHei", sans-serif',
      'xml:space': 'preserve',
    });
    const align = paragraph
      .getElementsByTagNameNS(W, 'jc')[0]
      ?.getAttributeNS(W, 'val');
    if (align === 'center' || align === 'right') {
      text.setAttribute('text-anchor', align === 'center' ? 'middle' : 'end');
      text.setAttribute(
        'x',
        String(align === 'center' ? width / 2 : width - (inset[2] || 0)),
      );
    } else {
      const indent = Number(
        paragraph
          .getElementsByTagNameNS(W, 'ind')[0]
          ?.getAttributeNS(W, 'firstLine') || 0,
      );
      text.setAttribute('x', String((inset[0] || 0) + indent / 15));
    }
    if (paragraph.getElementsByTagNameNS(W, 'b').length)
      text.setAttribute('font-weight', 'bold');
    if (paragraph.getElementsByTagNameNS(W, 'i').length)
      text.setAttribute('font-style', 'italic');
    text.textContent = [...paragraph.getElementsByTagNameNS(W, 't')]
      .map((node) => node.textContent)
      .join('');
    root.append(text);
    y += fontPx * 1.5;
  }
  return new TextEncoder().encode(new XMLSerializer().serializeToString(doc));
}

// shortcut: simple VML textbox shapes only; extend coverage when another shape has a regression fixture.
export function normalizeDocxVml(pkg: OoxmlPackage): boolean {
  const part = pkg.parts.get('word/document.xml');
  const contentTypes = pkg.parts.get('[Content_Types].xml');
  if (!part || !contentTypes || !part.content.includes('pict')) return false;
  const doc = parseXml(part.content);
  const types = parseXml(contentTypes.content);
  const relPart = pkg.parts.get('word/_rels/document.xml.rels');
  const rels = parseXml(relPart?.content || `<Relationships xmlns="${REL}"/>`);
  if (
    !doc ||
    !types ||
    types.documentElement.namespaceURI !== CT ||
    !rels ||
    rels.documentElement.namespaceURI !== REL
  ) {
    return false;
  }
  const styles = parseXml(
    pkg.parts.get('word/styles.xml')?.content || '<styles/>',
  );
  const defaultSize = styles
    ?.getElementsByTagNameNS(W, 'docDefaults')[0]
    ?.getElementsByTagNameNS(W, 'sz')[0]
    ?.getAttributeNS(W, 'val');
  const font = Number(defaultSize) / 2 / 0.75 || 14;
  let changed = false;
  let index = 1;
  for (const pict of [...doc.getElementsByTagNameNS(W, 'pict')]) {
    const shape = [...pict.children].find((node) => node.namespaceURI === V);
    if (
      !shape ||
      pict.getElementsByTagNameNS(V, 'group').length ||
      shape.closest('group') ||
      !(
        shape.localName === 'rect' ||
        shape.localName === 'roundrect' ||
        (shape.localName === 'shape' && shape.getAttributeNS(O, 'spt') === '13')
      ) ||
      !shape.getElementsByTagNameNS(W, 'txbxContent').length ||
      [...shape.getElementsByTagNameNS(V, 'imagedata')].some(
        (image) =>
          image.getAttributeNS(R, 'id') ||
          image.getAttributeNS(O, 'relid') ||
          image.getAttribute('src'),
      )
    )
      continue;
    const style = new Map(
      (shape.getAttribute('style') || '').split(';').map((declaration) => {
        const [key, value] = declaration.split(':');
        return [key.trim().toLowerCase(), value?.trim()] as const;
      }),
    );
    const width = lengthPx(style.get('width'));
    const height = lengthPx(style.get('height'));
    const x = lengthPx(style.get('left')) + lengthPx(style.get('margin-left'));
    const y = lengthPx(style.get('top')) + lengthPx(style.get('margin-top'));
    if (
      ![width, height, x, y].every(Number.isFinite) ||
      width <= 1 ||
      height <= 1 ||
      style.get('rotation') ||
      style.get('flip')
    )
      continue;
    while (
      pkg.binaryAssets.has(`word/media/preview-vml-${index}.svg`) ||
      [...rels.documentElement.children].some(
        (rel) => rel.getAttribute('Id') === `previewVml${index}`,
      )
    )
      index++;
    const id = `previewVml${index}`;
    const name = `preview-vml-${index}.svg`;
    const cx = Math.round(width * 9525);
    const cy = Math.round(height * 9525);
    const drawing = element(doc, W, 'w:drawing');
    const anchor = element(doc, WP, 'wp:anchor', {
      simplePos: 0,
      relativeHeight: Number(style.get('z-index')) || 0,
      behindDoc: Number(style.get('z-index')) < 0 ? 1 : 0,
      locked: 0,
      layoutInCell: 1,
      allowOverlap: 1,
      distT: 0,
      distB: 0,
      distL: 0,
      distR: 0,
    });
    anchor.append(element(doc, WP, 'wp:simplePos', { x: 0, y: 0 }));
    for (const [axis, offset, relative] of [
      ['H', x, style.get('mso-position-horizontal-relative') || 'column'],
      ['V', y, style.get('mso-position-vertical-relative') || 'paragraph'],
    ] as const) {
      const position = element(doc, WP, `wp:position${axis}`, {
        relativeFrom: relative,
      });
      const posOffset = element(doc, WP, 'wp:posOffset');
      posOffset.textContent = String(Math.round(offset * 9525));
      position.append(posOffset);
      anchor.append(position);
    }
    anchor.append(
      element(doc, WP, 'wp:extent', { cx, cy }),
      element(doc, WP, 'wp:wrapNone'),
      element(doc, WP, 'wp:docPr', { id: index, name }),
    );
    const graphic = element(doc, A, 'a:graphic');
    const data = element(doc, A, 'a:graphicData', { uri: PIC });
    const picture = element(doc, PIC, 'pic:pic');
    const fill = element(doc, PIC, 'pic:blipFill');
    const blip = element(doc, A, 'a:blip');
    blip.setAttributeNS(R, 'r:embed', id);
    fill.append(blip);
    picture.append(fill);
    data.append(picture);
    graphic.append(data);
    anchor.append(graphic);
    drawing.append(anchor);
    pict.replaceWith(drawing);
    pkg.binaryAssets.set(
      `word/media/${name}`,
      renderShape(shape, width, height, font),
    );
    rels.documentElement.append(
      element(rels, REL, 'Relationship', {
        Id: id,
        Type: `${R}/image`,
        Target: `media/${name}`,
      }),
    );
    types.documentElement.append(
      element(types, CT, 'Override', {
        PartName: `/word/media/${name}`,
        ContentType: 'image/svg+xml',
      }),
    );
    changed = true;
    index++;
  }
  if (!changed) return false;
  const serializer = new XMLSerializer();
  part.content = serializer.serializeToString(doc);
  contentTypes.content = serializer.serializeToString(types);
  pkg.parts.set('word/_rels/document.xml.rels', {
    name: 'word/_rels/document.xml.rels',
    content: serializer.serializeToString(rels),
  });
  return true;
}

// --- DrawingML preset geometry normalization ---
//
// @extend-ai/react-docx renders `wps:wsp` shapes itself, but its preset-geometry
// table only covers `line`, `flowChartDelay` and `rtTriangle`; every other
// preset (ellipse, connectors, round rectangles, diamonds, …) falls back to a
// plain rectangle. Those shapes are common in Word diagrams, so a bare rect is
// what a reader sees instead of the actual oval/connector.
//
// The renderer *does* understand explicit custom geometry: it reads an
// `<a:path>` block and replays moveTo/lnTo/cubicBezTo/close commands, scaling
// the `<a:path w h>` coordinate space onto the shape's pixel extent. So we
// rewrite the unsupported `a:prstGeom` into an equivalent `a:custGeom` built in
// a 100000×100000 unit box, leaving fill/stroke/rotation/text to the renderer.
//
// shortcut: covers the presets that show up in real documents; extend the table
// when another preset gets a regression fixture.

const SHAPE_UNIT = 100000;

type ShapePoint = [number, number];
type ShapeCommand = { op: 'M' | 'L'; x: number; y: number } | { op: 'Z' };

// The renderer replays custom geometry one command at a time, and its lazy
// multi-point match (cubicBezTo) stops at the first self-closing `<a:pt/>`,
// dropping every curve segment after the first point. Lines survive intact, so
// curves are flattened into short polylines instead of cubic commands.

function polylineCommands(
  points: ShapePoint[],
  close: boolean,
): ShapeCommand[] {
  const commands = points.map<ShapeCommand>(([x, y], index) => ({
    op: index === 0 ? 'M' : 'L',
    x: Math.round(x),
    y: Math.round(y),
  }));
  if (close) commands.push({ op: 'Z' });
  return commands;
}

function sampleEllipse(steps: number): ShapePoint[] {
  const center = SHAPE_UNIT / 2;
  const radius = SHAPE_UNIT / 2;
  return Array.from({ length: steps }, (_, index) => {
    const angle = (index / steps) * Math.PI * 2;
    return [
      center + radius * Math.cos(angle),
      center + radius * Math.sin(angle),
    ] as ShapePoint;
  });
}

// Points sampled along a cubic Bézier, excluding the start point.
function sampleCubic(
  from: ShapePoint,
  control1: ShapePoint,
  control2: ShapePoint,
  to: ShapePoint,
  steps: number,
): ShapePoint[] {
  return Array.from({ length: steps }, (_, index) => {
    const t = (index + 1) / steps;
    const u = 1 - t;
    return [
      u * u * u * from[0] +
        3 * u * u * t * control1[0] +
        3 * u * t * t * control2[0] +
        t * t * t * to[0],
      u * u * u * from[1] +
        3 * u * u * t * control1[1] +
        3 * u * t * t * control2[1] +
        t * t * t * to[1],
    ] as ShapePoint;
  });
}

function ellipseCommands(): ShapeCommand[] {
  return polylineCommands(sampleEllipse(72), true);
}

// Connectors are open strokes that run corner to corner inside the bounding box;
// the renderer applies rotation/flip from the shape transform.
function curvedConnectorCommands(): ShapeCommand[] {
  const e = SHAPE_UNIT;
  const m = e / 2;
  const points: ShapePoint[] = [
    [0, 0],
    ...sampleCubic([0, 0], [e / 3, 0], [e / 3, m], [m, m], 24),
    ...sampleCubic([m, m], [(e * 2) / 3, m], [(e * 2) / 3, e], [e, e], 24),
  ];
  return polylineCommands(points, false);
}

function straightConnectorCommands(): ShapeCommand[] {
  return polylineCommands(
    [
      [0, 0],
      [SHAPE_UNIT, SHAPE_UNIT],
    ],
    false,
  );
}

function bentConnector2Commands(): ShapeCommand[] {
  const e = SHAPE_UNIT;
  return polylineCommands(
    [
      [0, 0],
      [e, 0],
      [e, e],
    ],
    false,
  );
}

function bentConnector3Commands(): ShapeCommand[] {
  const e = SHAPE_UNIT;
  const m = e / 2;
  return polylineCommands(
    [
      [0, 0],
      [m, 0],
      [m, e],
      [e, e],
    ],
    false,
  );
}

const PRESET_COMMANDS: Record<string, () => ShapeCommand[]> = {
  ellipse: ellipseCommands,
  triangle: () =>
    polylineCommands(
      [
        [0, SHAPE_UNIT],
        [SHAPE_UNIT, SHAPE_UNIT],
        [SHAPE_UNIT / 2, 0],
      ],
      true,
    ),
  diamond: () =>
    polylineCommands(
      [
        [SHAPE_UNIT / 2, 0],
        [SHAPE_UNIT, SHAPE_UNIT / 2],
        [SHAPE_UNIT / 2, SHAPE_UNIT],
        [0, SHAPE_UNIT / 2],
      ],
      true,
    ),
  parallelogram: () =>
    polylineCommands(
      [
        [25000, 0],
        [SHAPE_UNIT, 0],
        [75000, SHAPE_UNIT],
        [0, SHAPE_UNIT],
      ],
      true,
    ),
  trapezoid: () =>
    polylineCommands(
      [
        [25000, 0],
        [75000, 0],
        [SHAPE_UNIT, SHAPE_UNIT],
        [0, SHAPE_UNIT],
      ],
      true,
    ),
  straightConnector1: straightConnectorCommands,
  bentConnector2: bentConnector2Commands,
  bentConnector3: bentConnector3Commands,
  bentConnector4: bentConnector3Commands,
  bentConnector5: bentConnector3Commands,
  curvedConnector2: curvedConnectorCommands,
  curvedConnector3: curvedConnectorCommands,
  curvedConnector4: curvedConnectorCommands,
  curvedConnector5: curvedConnectorCommands,
};

const CONNECTOR_PRESET = /^(?:straight|bent|curved)Connector\d+$/;

function buildCustGeom(doc: Document, commands: ShapeCommand[]) {
  const geom = element(doc, A, 'a:custGeom');
  const pathList = element(doc, A, 'a:pathLst');
  const path = element(doc, A, 'a:path', { w: SHAPE_UNIT, h: SHAPE_UNIT });
  for (const command of commands) {
    if (command.op === 'Z') {
      path.append(element(doc, A, 'a:close'));
      continue;
    }
    const point = element(doc, A, command.op === 'M' ? 'a:moveTo' : 'a:lnTo');
    point.append(element(doc, A, 'a:pt', { x: command.x, y: command.y }));
    path.append(point);
  }
  pathList.append(path);
  geom.append(pathList);
  return geom;
}

// --- DrawingML picture-filled shapes ---
//
// Word clips a picture into a shape with `<a:blipFill>` (e.g. a photo inside an
// ellipse callout). The renderer neither draws `blipFill` nor honors
// `a:fillRef idx="0"` ("no fill"): it resolves the fillRef's placeholder colour
// (often white) as a solid fill, so such callouts become opaque white blobs that
// hide the photo they are meant to show. We can't express a clipped picture
// through the shape renderer, so we rasterise the fill ourselves: build an SVG
// that embeds the related image clipped to the shape geometry (plus its outline)
// and point the shape's graphic at that SVG as a normal picture.

const EMU_PER_PX = 9525;
const IMAGE_MIME: Record<string, string> = {
  png: 'image/png',
  jpg: 'image/jpeg',
  jpeg: 'image/jpeg',
  gif: 'image/gif',
  bmp: 'image/bmp',
  webp: 'image/webp',
};

function emuToPx(value: string | null | undefined) {
  const emu = Number(value);
  return Number.isFinite(emu) && emu > 0 ? Math.round(emu / EMU_PER_PX) : 0;
}

function bytesToBase64(bytes: Uint8Array) {
  if (typeof btoa !== 'function') return undefined;
  let binary = '';
  const chunk = 0x8000;
  for (let index = 0; index < bytes.length; index += chunk) {
    binary += String.fromCharCode(...bytes.subarray(index, index + chunk));
  }
  return btoa(binary);
}

function fillClipMarkup(
  preset: string | undefined,
  width: number,
  height: number,
) {
  if (preset === 'ellipse') {
    return {
      clip: `<ellipse cx="${width / 2}" cy="${height / 2}" rx="${width / 2}" ry="${height / 2}"/>`,
      outline: (color: string, strokeWidth: number) =>
        `<ellipse cx="${width / 2}" cy="${height / 2}" rx="${Math.max(0, width / 2 - strokeWidth / 2)}" ry="${Math.max(0, height / 2 - strokeWidth / 2)}" fill="none" stroke="${color}" stroke-width="${strokeWidth}"/>`,
    };
  }
  const radius =
    preset === 'roundRect' ? Math.round(Math.min(width, height) * 0.16667) : 0;
  return {
    clip: `<rect x="0" y="0" width="${width}" height="${height}" rx="${radius}"/>`,
    outline: (color: string, strokeWidth: number) =>
      `<rect x="${strokeWidth / 2}" y="${strokeWidth / 2}" width="${Math.max(0, width - strokeWidth)}" height="${Math.max(0, height - strokeWidth)}" rx="${radius}" fill="none" stroke="${color}" stroke-width="${strokeWidth}"/>`,
  };
}

function shapeStroke(spPr: Element) {
  const line = spPr.getElementsByTagNameNS('*', 'ln')[0];
  if (!line || line.getElementsByTagNameNS('*', 'noFill').length)
    return undefined;
  const color = line
    .getElementsByTagNameNS('*', 'srgbClr')[0]
    ?.getAttribute('val');
  const width = emuToPx(line.getAttribute('w'));
  return {
    color: color ? `#${color}` : '#000000',
    width: Math.max(1, width || 1),
  };
}

function buildFillSvg(
  dataUri: string,
  preset: string | undefined,
  width: number,
  height: number,
  stroke: { color: string; width: number } | undefined,
) {
  const { clip, outline } = fillClipMarkup(preset, width, height);
  const outlineMarkup = stroke ? outline(stroke.color, stroke.width) : '';
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}"><defs><clipPath id="c">${clip}</clipPath></defs><image href="${dataUri}" x="0" y="0" width="${width}" height="${height}" preserveAspectRatio="none" clip-path="url(#c)"/>${outlineMarkup}</svg>`;
}

function buildPictureGraphic(
  doc: Document,
  relationId: string,
  cx: number,
  cy: number,
) {
  const graphic = element(doc, A, 'a:graphic');
  const graphicData = element(doc, A, 'a:graphicData', { uri: PIC });
  const picture = element(doc, PIC, 'pic:pic');
  const nvPicPr = element(doc, PIC, 'pic:nvPicPr');
  nvPicPr.append(
    element(doc, PIC, 'pic:cNvPr', { id: 0, name: 'PreviewFill' }),
    element(doc, PIC, 'pic:cNvPicPr'),
  );
  const blipFill = element(doc, PIC, 'pic:blipFill');
  const blip = element(doc, A, 'a:blip');
  blip.setAttributeNS(R, 'r:embed', relationId);
  const stretch = element(doc, A, 'a:stretch');
  stretch.append(element(doc, A, 'a:fillRect'));
  blipFill.append(blip, stretch);
  const spPr = element(doc, PIC, 'pic:spPr');
  const xfrm = element(doc, A, 'a:xfrm');
  xfrm.append(
    element(doc, A, 'a:off', { x: 0, y: 0 }),
    element(doc, A, 'a:ext', { cx, cy }),
  );
  const prstGeom = element(doc, A, 'a:prstGeom', { prst: 'rect' });
  prstGeom.append(element(doc, A, 'a:avLst'));
  spPr.append(xfrm, prstGeom);
  picture.append(nvPicPr, blipFill, spPr);
  graphicData.append(picture);
  graphic.append(graphicData);
  return graphic;
}

function relationshipsOf(rels: Document) {
  return rels.documentElement ? [...rels.documentElement.children] : [];
}

function partNameFromTarget(target: string) {
  const trimmed = target.trim();
  if (trimmed.startsWith('/')) return trimmed.slice(1);
  if (trimmed.startsWith('word/')) return trimmed;
  return `word/${trimmed}`;
}

/**
 * Convert picture-filled shapes (`a:blipFill`): an oval callout that clips a
 * photo is replaced by a picture whose media is an SVG rendering of that photo
 * clipped to the shape, so the image previews instead of an opaque fill.
 * Returns whether the document was changed.
 */
export function normalizeDocxPictureFills(pkg: OoxmlPackage): boolean {
  if (typeof document === 'undefined') return false;
  const part = pkg.parts.get('word/document.xml');
  if (!part || !part.content.includes('blipFill')) return false;
  const doc = parseXml(part.content);
  if (!doc) return false;
  const rels = parseXml(
    pkg.parts.get('word/_rels/document.xml.rels')?.content ||
      `<Relationships xmlns="${REL}"/>`,
  );
  const types = parseXml(
    pkg.parts.get('[Content_Types].xml')?.content || `<Types xmlns="${CT}"/>`,
  );
  if (!rels || !types) return false;

  let changed = false;
  let index = 1;
  // Match by local name: the `wps`/`a` prefixes and their bound URIs vary across
  // producers, but the element names do not.
  for (const wsp of [...doc.getElementsByTagNameNS('*', 'wsp')]) {
    const spPr =
      [...wsp.children].find((child) => child.localName === 'spPr') ??
      wsp.getElementsByTagNameNS('*', 'spPr')[0];
    const blipFill = spPr?.getElementsByTagNameNS('*', 'blipFill')[0];
    const blip = blipFill?.getElementsByTagNameNS('*', 'blip')[0];
    const relationId =
      blip?.getAttributeNS(R, 'embed') || blip?.getAttributeNS(R, 'link');
    if (!spPr || !relationId) continue;

    // Skip shapes nested in a group: replacing their graphic would drop the
    // group's other members.
    let graphic: Element | null = wsp;
    let grouped = false;
    while (
      graphic &&
      !(graphic.namespaceURI === A && graphic.localName === 'graphic')
    ) {
      if (graphic.namespaceURI === WPG) grouped = true;
      graphic = graphic.parentNode as Element | null;
    }
    if (!graphic || grouped) continue;

    const relationship = relationshipsOf(rels).find(
      (rel) => rel.getAttribute('Id') === relationId,
    );
    const target = relationship?.getAttribute('Target');
    if (!target) continue;
    const mediaName = partNameFromTarget(target);
    let bytes = pkg.binaryAssets.get(mediaName);
    if (!bytes) {
      const basename = mediaName.split('/').pop();
      const match = [...pkg.binaryAssets.keys()].find(
        (key) => key.split('/').pop() === basename,
      );
      if (match) bytes = pkg.binaryAssets.get(match);
    }
    const mime = IMAGE_MIME[target.split('.').pop()?.toLowerCase() ?? ''];
    if (!bytes || !mime) continue;
    const base64 = bytesToBase64(bytes);
    if (!base64) continue;

    const ext = spPr
      .getElementsByTagNameNS('*', 'xfrm')[0]
      ?.getElementsByTagNameNS('*', 'ext')[0];
    const cx = Number(ext?.getAttribute('cx')) || 0;
    const cy = Number(ext?.getAttribute('cy')) || 0;
    const width = emuToPx(String(cx)) || 1;
    const height = emuToPx(String(cy)) || 1;
    const preset = spPr
      .getElementsByTagNameNS('*', 'prstGeom')[0]
      ?.getAttribute('prst')
      ?.trim();

    const svg = new TextEncoder().encode(
      buildFillSvg(
        `data:${mime};base64,${base64}`,
        preset,
        width,
        height,
        shapeStroke(spPr),
      ),
    );
    while (
      pkg.binaryAssets.has(`word/media/preview-fill-${index}.svg`) ||
      relationshipsOf(rels).some(
        (rel) => rel.getAttribute('Id') === `previewFill${index}`,
      )
    ) {
      index++;
    }
    const svgName = `preview-fill-${index}.svg`;
    const svgId = `previewFill${index}`;
    pkg.binaryAssets.set(`word/media/${svgName}`, svg);
    rels.documentElement.append(
      element(rels, REL, 'Relationship', {
        Id: svgId,
        Type: `${R}/image`,
        Target: `media/${svgName}`,
      }),
    );
    types.documentElement.append(
      element(types, CT, 'Override', {
        PartName: `/word/media/${svgName}`,
        ContentType: 'image/svg+xml',
      }),
    );

    graphic.replaceWith(buildPictureGraphic(doc, svgId, cx, cy));

    // Drop the VML fallback of this AlternateContent so it doesn't additionally
    // render the unclipped source photo behind the clipped picture.
    let ancestor: Element | null = wsp.parentNode as Element | null;
    while (ancestor && ancestor.namespaceURI !== MC) {
      ancestor = ancestor.parentNode as Element | null;
    }
    if (ancestor?.localName === 'AlternateContent') {
      for (const child of [...ancestor.children]) {
        if (child.namespaceURI === MC && child.localName === 'Fallback') {
          ancestor.removeChild(child);
        }
      }
    }

    changed = true;
    index++;
  }

  if (!changed) return false;
  const serializer = new XMLSerializer();
  part.content = serializer.serializeToString(doc);
  pkg.parts.set('word/_rels/document.xml.rels', {
    name: 'word/_rels/document.xml.rels',
    content: serializer.serializeToString(rels),
  });
  const typesPart = pkg.parts.get('[Content_Types].xml');
  if (typesPart) {
    typesPart.content = serializer.serializeToString(types);
  } else {
    pkg.parts.set('[Content_Types].xml', {
      name: '[Content_Types].xml',
      content: serializer.serializeToString(types),
    });
  }
  return true;
}

// --- Large inline images in flowing text paragraphs ---
//
// When a paragraph spans a page break, @extend-ai/react-docx switches it to its
// wrapped-pretext renderer, which places every line at a fixed line height and
// measures an inline image as a text-width placeholder. The image is still
// drawn at its full pixel height, so the following lines are stacked on top of
// it (text covers the picture). Splitting a paragraph that mixes text with a
// large inline (non-floating) picture puts the picture in its own paragraph,
// where both the text paragraphs and the picture paragraph flow and paginate
// with their real heights.

const INLINE_BLOCK_IMAGE_MIN_HEIGHT_PX = 42; // ~2 lines of 12pt text
const INLINE_SPLIT_PARENT_NAMES = new Set([
  'body',
  'tc',
  'txbxContent',
  'sdtContent',
]);
const INLINE_SPLIT_PASSTHROUGH_NAMES = new Set([
  'proofErr',
  'bookmarkStart',
  'bookmarkEnd',
]);

// Height in px of a DrawingML inline picture inside a run child, if the child
// is such a picture; floating (`wp:anchor`) pictures are left alone.
function inlineDrawingHeightPx(child: Element) {
  if (child.namespaceURI !== W || child.localName !== 'drawing') {
    return undefined;
  }
  const inline = child.getElementsByTagNameNS(WP, 'inline')[0];
  const extent = inline?.getElementsByTagNameNS(WP, 'extent')[0];
  const cy = Number(extent?.getAttribute('cy'));
  return Number.isFinite(cy) ? cy / EMU_PER_PX : undefined;
}

function hasVisibleText(nodes: Element[]) {
  return nodes.some((node) =>
    [...node.getElementsByTagNameNS(W, 't')].some(
      (text) => (text.textContent ?? '').trim().length > 0,
    ),
  );
}

// Split paragraphs that mix text with a large inline picture so the picture
// gets its own paragraph. Returns whether the document was changed.
export function normalizeDocxInlineImages(pkg: OoxmlPackage): boolean {
  const part = pkg.parts.get('word/document.xml');
  if (!part || !part.content.includes('inline')) return false;
  const doc = parseXml(part.content);
  if (!doc) return false;

  let changed = false;
  for (const paragraph of [...doc.getElementsByTagNameNS(W, 'p')]) {
    const parent = paragraph.parentNode as Element | null;
    if (!parent || !INLINE_SPLIT_PARENT_NAMES.has(parent.localName)) continue;
    const pPr = [...paragraph.children].find(
      (child) => child.namespaceURI === W && child.localName === 'pPr',
    );
    // Splitting a numbered paragraph would duplicate its number on every piece.
    if (pPr?.getElementsByTagNameNS(W, 'numPr').length) continue;

    // Pieces are run lists; a large inline picture run becomes its own piece.
    const pieces: Element[][] = [];
    let current: Element[] = [];
    let sawLargeImage = false;
    let unsupported = false;

    const flushText = () => {
      if (current.length) pieces.push(current);
      current = [];
    };
    const cloneRun = (source: Element, parts: Element[]) => {
      const run = source.cloneNode(false) as Element;
      for (const part of parts) run.appendChild(part);
      return run;
    };

    for (const child of [...paragraph.children]) {
      if (child === pPr) continue;
      if (
        child.namespaceURI === W &&
        INLINE_SPLIT_PASSTHROUGH_NAMES.has(child.localName)
      ) {
        current.push(child.cloneNode(true) as Element);
        continue;
      }
      if (child.namespaceURI !== W || child.localName !== 'r') {
        // Hyperlinks, tracked changes, fields, ... keep the original paragraph.
        unsupported = true;
        break;
      }
      const runChildren = [...child.children];
      if (
        !runChildren.some(
          (node) =>
            (inlineDrawingHeightPx(node) ?? 0) >=
            INLINE_BLOCK_IMAGE_MIN_HEIGHT_PX,
        )
      ) {
        current.push(child.cloneNode(true) as Element);
        continue;
      }

      // A run can hold text and a picture together; keep the rPr with each part.
      const rPr = runChildren.find(
        (node) => node.namespaceURI === W && node.localName === 'rPr',
      );
      let pending: Element[] = [];
      const flushPending = () => {
        if (!pending.length) return;
        current.push(
          cloneRun(child, [
            ...(rPr ? [rPr.cloneNode(true) as Element] : []),
            ...pending,
          ]),
        );
        pending = [];
      };
      for (const node of runChildren) {
        if (node === rPr) continue;
        const height = inlineDrawingHeightPx(node);
        if (
          height !== undefined &&
          height >= INLINE_BLOCK_IMAGE_MIN_HEIGHT_PX
        ) {
          flushPending();
          flushText();
          pieces.push([
            cloneRun(child, [
              ...(rPr ? [rPr.cloneNode(true) as Element] : []),
              node.cloneNode(true) as Element,
            ]),
          ]);
          sawLargeImage = true;
          continue;
        }
        pending.push(node.cloneNode(true) as Element);
      }
      flushPending();
    }
    flushText();

    if (unsupported || !sawLargeImage) continue;
    if (pieces.length < 2 || !pieces.some(hasVisibleText)) continue;

    pieces.forEach((nodes, index) => {
      const piece = paragraph.cloneNode(false) as Element;
      const piecePPr = pPr?.cloneNode(true) as Element | undefined;
      if (piecePPr) {
        // A trailing section break must only stay on the last piece.
        if (index < pieces.length - 1) {
          for (const sectPr of [
            ...piecePPr.getElementsByTagNameNS(W, 'sectPr'),
          ]) {
            sectPr.remove();
          }
        }
        // Inline pictures did not carry paragraph spacing; keep before spacing
        // on the first piece and after spacing on the last one.
        if (index > 0 || index < pieces.length - 1) {
          let spacing = [...piecePPr.children].find(
            (node) => node.namespaceURI === W && node.localName === 'spacing',
          );
          if (!spacing) {
            spacing = element(doc, W, 'w:spacing');
            piecePPr.appendChild(spacing);
          }
          if (index > 0) {
            spacing.removeAttributeNS(W, 'before');
            spacing.removeAttributeNS(W, 'beforeLines');
            spacing.removeAttributeNS(W, 'beforeAutospacing');
            spacing.setAttributeNS(W, 'w:before', '0');
            spacing.setAttributeNS(W, 'w:beforeLines', '0');
          }
          if (index < pieces.length - 1) {
            spacing.removeAttributeNS(W, 'after');
            spacing.removeAttributeNS(W, 'afterLines');
            spacing.removeAttributeNS(W, 'afterAutospacing');
            spacing.setAttributeNS(W, 'w:after', '0');
            spacing.setAttributeNS(W, 'w:afterLines', '0');
          }
        }
        piece.appendChild(piecePPr);
      }
      for (const node of nodes) piece.appendChild(node);
      parent.insertBefore(piece, paragraph);
    });
    parent.removeChild(paragraph);
    changed = true;
  }

  if (!changed) return false;
  part.content = new XMLSerializer().serializeToString(doc);
  return true;
}

/**
 * Convert DrawingML preset shapes the renderer can't draw (ellipse, connectors,
 * basic polygons) into equivalent custom geometry, so they no longer collapse to
 * a plain rectangle. Returns whether the document was changed.
 */
export function normalizeDocxDrawingShapes(pkg: OoxmlPackage): boolean {
  const part = pkg.parts.get('word/document.xml');
  if (!part || !part.content.includes('prstGeom')) return false;
  const doc = parseXml(part.content);
  if (!doc) return false;

  let changed = false;
  // Snapshot before mutating: replacing nodes during a live NodeList walk would
  // skip siblings.
  for (const prstGeom of [...doc.getElementsByTagNameNS(A, 'prstGeom')]) {
    const preset = prstGeom.getAttribute('prst')?.trim();
    const build = preset ? PRESET_COMMANDS[preset] : undefined;
    const spPr = prstGeom.parentNode as Element | null;
    if (!build || !spPr) continue;

    const custGeom = buildCustGeom(doc, build());
    spPr.replaceChild(custGeom, prstGeom);

    // An open connector stroke would otherwise be painted as a filled
    // silhouette from an inherited fill, so force no fill and drop any fill that
    // sits directly in the shape properties (the renderer's fillRef fallback
    // reads from style, but a leading noFill wins over it).
    if (CONNECTOR_PRESET.test(preset!)) {
      for (const child of [...spPr.children]) {
        if (
          child.namespaceURI === A &&
          ['solidFill', 'gradFill', 'pattFill', 'grpFill', 'noFill'].includes(
            child.localName,
          )
        ) {
          spPr.removeChild(child);
        }
      }
      spPr.insertBefore(element(doc, A, 'a:noFill'), custGeom.nextSibling);
    }
    changed = true;
  }

  if (!changed) return false;
  part.content = new XMLSerializer().serializeToString(doc);
  return true;
}
