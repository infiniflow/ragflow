import JSZip from 'jszip';
import { getLocalizedDateFormatter } from './excel-dates';

it.each([
  ['0', 45658],
  ['1', 44196],
] as const)(
  'formats only numeric cells with localized styles (date1904=%s)',
  async (date1904, serial) => {
    const zip = new JSZip();
    zip.file(
      'xl/workbook.xml',
      `<workbook><workbookPr date1904="${date1904}"/></workbook>`,
    );
    zip.file(
      'xl/styles.xml',
      `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
      <numFmts><numFmt numFmtId="30" formatCode="0.00"/></numFmts>
      <cellXfs><xf numFmtId="0"/><xf numFmtId="31"/><xf numFmtId="33"/><xf numFmtId="30"/></cellXfs>
    </styleSheet>`,
    );
    const format = await getLocalizedDateFormatter(zip);
    const xml = `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row>
      <c s="1"><v>${serial}</v></c><c s="2" t="n"><f>1/2</f><v>0.5</v></c>
      <c><v>${serial}</v></c><c s="1" t="s"><v>1</v></c><c s="3"><v>123</v></c>
    </row></sheetData></worksheet>`;
    const sheet = new DOMParser().parseFromString(
      format!(xml),
      'application/xml',
    );
    expect(
      Array.from(sheet.querySelectorAll('c'), (cell) => [
        cell.getAttribute('t'),
        cell.textContent,
      ]),
    ).toEqual([
      ['str', '2025-01-01'],
      ['str', '12:00:00'],
      [null, String(serial)],
      ['s', '1'],
      [null, '123'],
    ]);
  },
);

it('compares style indices and custom format IDs as numbers', async () => {
  const zip = new JSZip();
  zip.file(
    'xl/styles.xml',
    `<styleSheet>
      <numFmts><numFmt numFmtId="031" formatCode="0.00"/></numFmts>
      <cellXfs><xf/><xf numFmtId="30"/><xf numFmtId="31"/></cellXfs>
    </styleSheet>`,
  );
  const format = await getLocalizedDateFormatter(zip);
  const xml = `<worksheet><sheetData><row>
    <c s="01"><v>45658</v></c><c s="2"><v>45658</v></c>
  </row></sheetData></worksheet>`;
  const sheet = new DOMParser().parseFromString(
    format!(xml),
    'application/xml',
  );
  expect(Array.from(sheet.querySelectorAll('v'), (v) => v.textContent)).toEqual(
    ['2025-01-01', '45658'],
  );
});

it.each([
  ['ja-JP', 34, 45658, '2025年1月'],
  ['ja', 35, 45660, '1月3日'],
  ['ko-KR', 35, 45658, '2025-01-01'],
  ['zh-CN', 34, 45658.5, '12:00:00'],
  ['zh-Hant-TW', 52, 45658.5, '12:00:00'],
  ['zh-Hans', 52, 45658.5, '2025年1月'],
  ['KO_kr', 53, 45660, '2025-01-03'],
  ['ko-KR', 54, 45660, '01-03'],
  ['', 34, 45658, '2025-01-01'],
  ['', 55, 0.5, '12:00:00'],
  ['en-GB', 56, 45658.5, '2025-01-01 12:00:00'],
] as const)(
  'resolves %s format %i for serial %f',
  async (language, id, serial, expected) => {
    const zip = new JSZip();
    if (language) {
      zip.file(
        'docProps/core.xml',
        `<coreProperties xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:language>${language}</dc:language></coreProperties>`,
      );
    }
    zip.file(
      'xl/styles.xml',
      `<styleSheet><cellXfs><xf/><xf numFmtId="${id}"/></cellXfs></styleSheet>`,
    );
    const format = await getLocalizedDateFormatter(zip);
    const xml = `<worksheet><sheetData><row><c s="1"><v>${serial}</v></c></row></sheetData></worksheet>`;
    expect(format!(xml)).toContain(`<v>${expected}</v>`);
  },
);
