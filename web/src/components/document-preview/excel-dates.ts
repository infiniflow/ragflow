import type JSZip from 'jszip';
import { SSF } from 'xlsx';

const dateFormat = 'yyyy-mm-dd';
const timeFormat = 'hh:mm:ss';

// Match the ingestor for regional built-ins. A viewer's UI language may
// differ from the workbook's, particularly for Japanese and Korean dates.
function displayFormat(id: number, language: string) {
  if (id === 32 || id === 33) return timeFormat;
  const [lang, region] = language.split('-');
  if (lang === 'ja') {
    if ([34, 52, 55].includes(id)) return 'yyyy"年"m"月"';
    if ([35, 53, 56].includes(id)) return 'm"月"d"日"';
    return dateFormat;
  }
  if (lang === 'ko') {
    return [28, 29, 51, 54, 58].includes(id) ? 'mm-dd' : dateFormat;
  }
  if (lang === 'zh') {
    if ([34, 35, 55, 56].includes(id)) return timeFormat;
    if (region === 'hant' || region === 'tw') {
      if (id === 52 || id === 53) return timeFormat;
    } else if (region === 'hans' || region === 'cn') {
      if ([27, 36, 50, 52, 57].includes(id)) return 'yyyy"年"m"月"';
      if ([28, 29, 51, 53, 54, 58].includes(id)) return 'm"月"d"日"';
    }
  }
  return [34, 35, 52, 53, 55, 56].includes(id) ? null : dateFormat;
}

function ambiguousFormat(serial: number) {
  if (serial < 1) return timeFormat;
  return Number.isInteger(serial) ? dateFormat : `${dateFormat} ${timeFormat}`;
}

export async function getLocalizedDateFormatter(zip: JSZip) {
  const styles = await zip.file('xl/styles.xml')?.async('string');
  if (!styles) return;
  const parser = new DOMParser();
  const doc = parser.parseFromString(styles, 'application/xml');
  const overrides = new Set(
    Array.from(doc.querySelectorAll('numFmts > numFmt'), (el) =>
      Number(el.getAttribute('numFmtId')),
    ),
  );
  const localized = new Map<number, string | null>();
  const core = await zip.file('docProps/core.xml')?.async('string');
  const language = core
    ? (parser
        .parseFromString(core, 'application/xml')
        .getElementsByTagNameNS(
          'http://purl.org/dc/elements/1.1/',
          'language',
        )[0]
        ?.textContent?.trim()
        .toLowerCase()
        .replaceAll('_', '-') ?? '')
    : '';
  doc.querySelectorAll('cellXfs > xf').forEach((xf, index) => {
    const format = Number(xf.getAttribute('numFmtId'));
    if (!Number.isInteger(format) || overrides.has(format)) return;
    if ((format >= 27 && format <= 36) || (format >= 50 && format <= 58)) {
      localized.set(index, displayFormat(format, language));
    }
  });
  if (!localized.size) return;

  const workbook = await zip.file('xl/workbook.xml')?.async('string');
  const epoch = parser
    .parseFromString(workbook ?? '', 'application/xml')
    .querySelector('workbookPr')
    ?.getAttribute('date1904');
  const date1904 = epoch === '1' || epoch === 'true';

  return (xml: string) => {
    const sheet = parser.parseFromString(xml, 'application/xml');
    let changed = false;
    sheet.querySelectorAll('sheetData > row > c').forEach((cell) => {
      const format = localized.get(Number(cell.getAttribute('s') ?? '0'));
      const type = cell.getAttribute('t');
      if (format === undefined || (type && type !== 'n')) return;
      const value = cell.querySelector('v');
      if (!value?.textContent?.trim()) return;
      const serial = Number(value.textContent);
      if (!Number.isFinite(serial) || serial < 0 || serial > 2958465) return;
      const text = SSF.format(format ?? ambiguousFormat(serial), serial, {
        date1904,
      });
      if (!text) return;
      cell.querySelector('f')?.remove();
      cell.setAttribute('t', 'str');
      value.textContent = text;
      changed = true;
    });
    return changed ? new XMLSerializer().serializeToString(sheet) : xml;
  };
}
