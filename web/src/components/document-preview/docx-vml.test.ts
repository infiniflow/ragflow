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
import {
  normalizeDocxDrawingShapes,
  normalizeDocxInlineImages,
  normalizeDocxPictureFills,
} from './docx-vml';

const W = 'http://schemas.openxmlformats.org/wordprocessingml/2006/main';
const WP =
  'http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing';
const A = 'http://schemas.openxmlformats.org/drawingml/2006/main';
const WPS = 'http://schemas.microsoft.com/office/word/2010/wordprocessingShape';
const R = 'http://schemas.openxmlformats.org/officeDocument/2006/relationships';
const REL = 'http://schemas.openxmlformats.org/package/2006/relationships';
const CT = 'http://schemas.openxmlformats.org/package/2006/content-types';

function makePackage(shapeXml: string): OoxmlPackage {
  const documentXml = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="${W}" xmlns:wp="${WP}" xmlns:a="${A}" xmlns:wps="${WPS}"><w:body><w:p><w:r><w:drawing><wp:anchor>
<a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><wps:wsp><wps:spPr>
<a:xfrm><a:off x="0" y="0"/><a:ext cx="100" cy="100"/></a:xfrm>
${shapeXml}
<a:ln w="12700"><a:solidFill><a:srgbClr val="0000FF"/></a:solidFill></a:ln>
</wps:spPr></wps:wsp></a:graphicData></a:graphic>
</wp:anchor></w:drawing></w:r></w:p></w:body></w:document>`;
  return {
    parts: new Map([
      [
        'word/document.xml',
        { name: 'word/document.xml', content: documentXml },
      ],
    ]),
    binaryAssets: new Map(),
  };
}

const contentOf = (pkg: OoxmlPackage) =>
  pkg.parts.get('word/document.xml')!.content;

describe('normalizeDocxDrawingShapes', () => {
  it('rewrites an ellipse preset into custom geometry', () => {
    const pkg = makePackage(
      '<a:prstGeom prst="ellipse"><a:avLst/></a:prstGeom><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill>',
    );

    expect(normalizeDocxDrawingShapes(pkg)).toBe(true);

    const content = contentOf(pkg);
    expect(content).not.toContain('prst="ellipse"');
    expect(content).toContain('a:custGeom');
    // Curves are flattened into line segments the renderer can replay.
    expect(content).toContain('a:lnTo');
    expect(content).not.toContain('a:cubicBezTo');
    // Fill on a closed shape is left untouched.
    expect(content).toContain('srgbClr val="FF0000"');
  });

  it('turns a connector stroke open and clears its fill', () => {
    const pkg = makePackage(
      '<a:prstGeom prst="curvedConnector3"><a:avLst/></a:prstGeom><a:solidFill><a:srgbClr val="FFFFFF"/></a:solidFill>',
    );

    expect(normalizeDocxDrawingShapes(pkg)).toBe(true);

    const content = contentOf(pkg);
    expect(content).not.toContain('prst="curvedConnector3"');
    expect(content).toContain('a:lnTo');
    expect(content).toContain('a:noFill');
    // The inherited white fill must be dropped so the curve is not painted.
    expect(content).not.toContain('srgbClr val="FFFFFF"');
  });

  it('leaves documents without supported presets untouched', () => {
    const pkg = makePackage('<a:prstGeom prst="rect"><a:avLst/></a:prstGeom>');
    const before = contentOf(pkg);

    expect(normalizeDocxDrawingShapes(pkg)).toBe(false);
    expect(contentOf(pkg)).toBe(before);
  });
});

describe('normalizeDocxPictureFills', () => {
  function makePicturePackage(): OoxmlPackage {
    const documentXml = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="${W}" xmlns:wp="${WP}" xmlns:a="${A}" xmlns:wps="${WPS}" xmlns:r="${R}"><w:body><w:p><w:r><w:drawing><wp:anchor>
<wp:extent cx="952500" cy="952500"/>
<a:graphic><a:graphicData uri="${WPS}"><wps:wsp><wps:spPr>
<a:xfrm><a:off x="0" y="0"/><a:ext cx="952500" cy="952500"/></a:xfrm>
<a:prstGeom prst="ellipse"><a:avLst/></a:prstGeom>
<a:blipFill><a:blip r:embed="rId5"/><a:stretch><a:fillRect/></a:stretch></a:blipFill>
<a:ln><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill></a:ln>
</wps:spPr></wps:wsp></a:graphicData></a:graphic>
</wp:anchor></w:drawing></w:r></w:p></w:body></w:document>`;
    return {
      parts: new Map([
        [
          'word/document.xml',
          { name: 'word/document.xml', content: documentXml },
        ],
        [
          'word/_rels/document.xml.rels',
          {
            name: 'word/_rels/document.xml.rels',
            content: `<Relationships xmlns="${REL}"><Relationship Id="rId5" Type="${R}/image" Target="media/image1.png"/></Relationships>`,
          },
        ],
        [
          '[Content_Types].xml',
          { name: '[Content_Types].xml', content: `<Types xmlns="${CT}"/>` },
        ],
      ]),
      binaryAssets: new Map([
        ['word/media/image1.png', new Uint8Array([0x89, 0x50, 0x4e, 0x47])],
      ]),
    };
  }

  it('renders a picture-filled ellipse as a clipped SVG picture', () => {
    const pkg = makePicturePackage();

    expect(normalizeDocxPictureFills(pkg)).toBe(true);

    const content = contentOf(pkg);
    expect(content).not.toContain('wps:wsp');
    expect(content).not.toContain('<a:blipFill');
    expect(content).toContain('pic:pic');
    expect(content).toContain('r:embed="previewFill1"');

    const svg = new TextDecoder().decode(
      pkg.binaryAssets.get('word/media/preview-fill-1.svg')!,
    );
    expect(svg).toContain('<clipPath');
    expect(svg).toContain('<ellipse');
    expect(svg).toContain('data:image/png;base64,');
    expect(svg).toContain('stroke="#FF0000"');
  });

  it('leaves shapes without a picture fill untouched', () => {
    const pkg = makePackage(
      '<a:prstGeom prst="ellipse"><a:avLst/></a:prstGeom>',
    );
    expect(normalizeDocxPictureFills(pkg)).toBe(false);
  });
});

describe('normalizeDocxInlineImages', () => {
  const inlineImage = (cy: number) =>
    `<w:r><w:drawing><wp:inline><wp:extent cx="${cy}" cy="${cy}"/><a:graphic/></wp:inline></w:drawing></w:r>`;

  function makeParagraphPackage(body: string): OoxmlPackage {
    const documentXml = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="${W}" xmlns:wp="${WP}" xmlns:a="${A}"><w:body>${body}</w:body></w:document>`;
    return {
      parts: new Map([
        [
          'word/document.xml',
          { name: 'word/document.xml', content: documentXml },
        ],
      ]),
      binaryAssets: new Map(),
    };
  }

  it('splits a text paragraph around a large inline picture', () => {
    // 2,000,000 EMU ≈ 210 px, well over two text lines.
    const pkg = makeParagraphPackage(
      `<w:p><w:pPr><w:spacing w:before="120" w:after="240" w:line="312" w:lineRule="auto"/></w:pPr><w:r><w:t>before</w:t></w:r>${inlineImage(2000000)}<w:r><w:t>after</w:t></w:r></w:p>`,
    );

    expect(normalizeDocxInlineImages(pkg)).toBe(true);

    const content = contentOf(pkg);
    expect(content.match(/<w:p[ >]/g)).toHaveLength(3);
    const beforeAt = content.indexOf('>before<');
    const imageAt = content.indexOf('<w:drawing');
    const afterAt = content.indexOf('>after<');
    expect(beforeAt).toBeGreaterThan(-1);
    expect(imageAt).toBeGreaterThan(beforeAt);
    expect(afterAt).toBeGreaterThan(imageAt);
    // Spacing is kept only on the outer paragraphs.
    expect(content).toContain('w:after="0"');
    expect(content).toContain('w:before="0"');
  });

  it('leaves a small inline icon inside the paragraph', () => {
    // 228,600 EMU = 24 px, about one text line.
    const pkg = makeParagraphPackage(
      `<w:p><w:r><w:t>label</w:t></w:r>${inlineImage(228600)}<w:r><w:t>text</w:t></w:r></w:p>`,
    );

    expect(normalizeDocxInlineImages(pkg)).toBe(false);
  });

  it('leaves floating picture paragraphs untouched', () => {
    const pkg = makeParagraphPackage(
      `<w:p><w:r><w:t>text</w:t></w:r><w:r><w:drawing><wp:anchor><wp:extent cx="2000000" cy="2000000"/><a:graphic/></wp:anchor></w:drawing></w:r></w:p>`,
    );

    expect(normalizeDocxInlineImages(pkg)).toBe(false);
  });
});
