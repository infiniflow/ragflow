#  Licensed under the Apache License, Version 2.0 (the "License");
#  you may not use this file except in compliance with the License.
#  You may obtain a copy of the License at
#
#      http://www.apache.org/licenses/LICENSE-2.0
#
#  Unless required by applicable law or agreed to in writing, software
#  distributed under the License is distributed on an "AS IS" BASIS,
#  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
#  See the License for the specific language governing permissions and
#  limitations under the License.
#

import csv
import logging
import re
import sys
from io import BytesIO, StringIO

import pandas as pd
from openpyxl import Workbook, load_workbook

from rag.nlp import decode_text, find_codec
from rag.utils.lazy_image import LazyImage

# copied from `/openpyxl/cell/cell.py`
ILLEGAL_CHARACTERS_RE = re.compile(r"[\000-\010]|[\013-\014]|[\016-\037]")

# The separators a spreadsheet actually writes into a file named ".csv". Excel
# writes the list separator of the machine's locale, which is a semicolon across
# most of Europe, and a tab separated export is routinely saved as .csv.
CSV_DELIMITERS = (",", ";", "\t", "|")

# How much of the file the detection looks at. A separator that holds for the
# first rows holds for the file.
CSV_SAMPLE_CHARS = 64 * 1024
CSV_SAMPLE_ROWS = 20


def _consistent_column_count(sample, delimiter, truncated):
    """Columns per row under `delimiter`, or 0 when the rows disagree.

    A separator the file was not written with either does not occur at all (one
    column) or occurs by accident, and then the rows do not line up. Requiring
    the same count on every row is what keeps a comma inside a sentence, or a
    semicolon inside a quoted field, from being read as a separator.

    When `truncated` is set, the sample is a prefix of a longer file, so the row
    it ends in stops wherever the read did, between two fields or inside a
    quoted one. That row is left out rather than counted as having fewer columns,
    also when it is the last of the CSV_SAMPLE_ROWS rows sampled.
    """
    rows = []
    reader = csv.reader(StringIO(sample, newline=""), delimiter=delimiter)
    try:
        for row in reader:
            if any(cell.strip() for cell in row):  # a blank or whitespace-only line says nothing
                rows.append(row)
                if len(rows) == CSV_SAMPLE_ROWS:
                    break
    except csv.Error:
        return 0
    if truncated and len(rows) > 1 and reader.line_num == len(StringIO(sample, newline="").readlines()):
        rows.pop()
    count = 0
    for row in rows:
        if count and len(row) != count:
            return 0
        count = len(row)
    return count if count > 1 else 0


def detect_csv_delimiter(text):
    """The separator `text` was written with, defaulting to a comma.

    `pandas.read_csv` and `csv.reader` both default to a comma, and reading a
    semicolon separated export with one does not fail: it returns a single
    column holding the whole row, separators included.
    """
    truncated = len(text) > CSV_SAMPLE_CHARS
    sample = text[:CSV_SAMPLE_CHARS]
    best_delimiter, best_columns = ",", 0
    for delimiter in CSV_DELIMITERS:
        columns = _consistent_column_count(sample, delimiter, truncated)
        if columns > best_columns:
            best_delimiter, best_columns = delimiter, columns
    return best_delimiter


class RAGFlowExcelParser:
    @staticmethod
    def _read_csv(file_like_object):
        if isinstance(file_like_object, str):
            with open(file_like_object, "rb") as file:
                binary = file.read()
        else:
            file_like_object.seek(0)
            binary = file_like_object.read()
        text, _ = decode_text(binary, document_type="CSV document")
        return pd.read_csv(StringIO(text), sep=detect_csv_delimiter(text), on_bad_lines="skip")

    @staticmethod
    def _load_excel_to_workbook(file_like_object):
        if isinstance(file_like_object, bytes):
            file_like_object = BytesIO(file_like_object)

        # Read first 4 bytes to determine file type
        file_like_object.seek(0)
        file_head = file_like_object.read(4)
        file_like_object.seek(0)

        if not (file_head.startswith(b"PK\x03\x04") or file_head.startswith(b"\xd0\xcf\x11\xe0")):
            logging.info("Not an Excel file, converting CSV to Excel Workbook")

            try:
                df = RAGFlowExcelParser._read_csv(file_like_object)
                return RAGFlowExcelParser._dataframe_to_workbook(df)

            except Exception as e_csv:
                raise Exception(f"Failed to parse CSV and convert to Excel Workbook: {e_csv}")

        try:
            return load_workbook(file_like_object, data_only=True)
        except Exception as e:
            logging.info(f"openpyxl load error: {e}, try pandas instead")
            try:
                file_like_object.seek(0)
                try:
                    dfs = pd.read_excel(file_like_object, sheet_name=None)
                    return RAGFlowExcelParser._dataframe_to_workbook(dfs)
                except Exception as ex:
                    logging.info(f"pandas with default engine load error: {ex}, try calamine instead")
                    file_like_object.seek(0)
                    df = pd.read_excel(file_like_object, engine="calamine")
                    return RAGFlowExcelParser._dataframe_to_workbook(df)
            except Exception as e_pandas:
                raise Exception(f"pandas.read_excel error: {e_pandas}, original openpyxl error: {e}")

    @staticmethod
    def _clean_dataframe(df: pd.DataFrame):
        def clean_string(s):
            if isinstance(s, str):
                return ILLEGAL_CHARACTERS_RE.sub(" ", s)
            return s

        return df.apply(lambda col: col.map(clean_string))

    @staticmethod
    def _fill_worksheet_from_dataframe(ws, df: pd.DataFrame):
        for col_num, column_name in enumerate(df.columns, 1):
            ws.cell(row=1, column=col_num, value=column_name)
        for row_num, row in enumerate(df.values, 2):
            for col_num, value in enumerate(row, 1):
                ws.cell(row=row_num, column=col_num, value=value)

    @staticmethod
    def _dataframe_to_workbook(df):
        # `pd.read_excel(sheet_name=None)` returns a dict whatever the sheet count,
        # and a one-entry dict has no `.apply`, so it must not fall through to the
        # single-frame path below.
        if isinstance(df, dict):
            return RAGFlowExcelParser._dataframes_to_workbook(df)

        df = RAGFlowExcelParser._clean_dataframe(df)
        wb = Workbook()
        ws = wb.active
        ws.title = "Data"
        RAGFlowExcelParser._fill_worksheet_from_dataframe(ws, df)
        return wb

    @staticmethod
    def _dataframes_to_workbook(dfs: dict):
        wb = Workbook()
        default_sheet = wb.active
        wb.remove(default_sheet)

        for sheet_name, df in dfs.items():
            df = RAGFlowExcelParser._clean_dataframe(df)
            ws = wb.create_sheet(title=sheet_name)
            RAGFlowExcelParser._fill_worksheet_from_dataframe(ws, df)
        return wb

    @staticmethod
    def _image_cell_span(img):
        """Return an image's 1-based (row_from, col_from, row_to, col_to)."""
        anchor = img.anchor
        r1, c1 = anchor._from.row + 1, anchor._from.col + 1
        if hasattr(anchor, "_to"):
            r2, c2 = anchor._to.row + 1, anchor._to.col + 1
        else:
            r2, c2 = r1, c1
        return r1, c1, r2, c2

    @staticmethod
    def _extract_images_from_worksheet(ws, sheetname=None):
        """
        Extract images from a worksheet and enrich them with vision-based descriptions.

        Returns: List[dict]
        """
        images = getattr(ws, "_images", [])
        if not images:
            return []

        raw_items = []

        for img in images:
            try:
                img_bytes = img._data()
                lazy_img = LazyImage([img_bytes])

                r1, c1, r2, c2 = RAGFlowExcelParser._image_cell_span(img)
                span = "single_cell" if r1 == r2 and c1 == c2 else "multi_cell"

                item = {
                    "sheet": sheetname or ws.title,
                    "image": lazy_img,
                    "image_description": "",
                    "row_from": r1,
                    "col_from": c1,
                    "row_to": r2,
                    "col_to": c2,
                    "span_type": span,
                }
                raw_items.append(item)
            except Exception:
                continue
        return raw_items

    @staticmethod
    def _get_actual_row_count(ws):
        max_row = ws.max_row
        if not max_row:
            return 0
        if max_row <= 10000:
            return max_row

        max_col = min(ws.max_column or 1, 50)

        # max_row is often inflated by styling far below real data. Scan only
        # materialized cells so we do not call ws.cell() on every empty row.
        highest = 0
        for (row_idx, col_idx), cell in ws._cells.items():
            if col_idx > max_col:
                continue
            if cell.value is not None and str(cell.value).strip():
                highest = max(highest, row_idx)

        if highest:
            logging.debug(
                "Excel row scan: max_row=%s max_col=%s detected_highest_data_row=%s",
                max_row,
                max_col,
                highest,
            )
        return highest

    @staticmethod
    def _get_actual_column_count(ws):
        """Return the last column the table parser actually consumes.

        A worksheet's ``<dimension>`` tag records the used range, and Excel
        inflates it whenever a style is applied to a far column even with no
        value written there. openpyxl materialises a cell object for every
        column that tag declares, so iterating unbounded over a four-column
        sheet can yield 16384 cells per row: slow to walk and, before this
        bound, thousands of phantom columns for header parsing to name.

        Width comes from real content only: a materialized cell holding a
        non-whitespace value, a populated merged range (the table parser
        resolves every cell of the span from its anchor), or a single-cell
        image (placed into its anchored row/column by the table parser).
        Only materialized cells are inspected, so this costs one pass over the
        cells that exist rather than one per declared column.
        """
        highest = 0
        for (_row_idx, col_idx), cell in ws._cells.items():
            value = cell.value
            if value is not None and str(value).strip():
                highest = max(highest, col_idx)

        for merged_range in getattr(getattr(ws, "merged_cells", None), "ranges", ()):
            anchor = ws._cells.get((merged_range.min_row, merged_range.min_col))
            if anchor is not None and anchor.value is not None and str(anchor.value).strip():
                highest = max(highest, merged_range.max_col)

        for img in getattr(ws, "_images", ()) or ():
            try:
                r1, c1, r2, c2 = RAGFlowExcelParser._image_cell_span(img)
            except (AttributeError, IndexError, TypeError):
                continue
            if r1 == r2 and c1 == c2:
                highest = max(highest, c1)
        return highest

    @staticmethod
    def _get_rows_limited(ws):
        actual_rows = RAGFlowExcelParser._get_actual_row_count(ws)
        if actual_rows == 0:
            return []
        actual_cols = RAGFlowExcelParser._get_actual_column_count(ws)
        if actual_cols == 0:
            return []
        return list(ws.iter_rows(min_row=1, max_row=actual_rows, max_col=actual_cols))

    def html(self, fnm, chunk_rows=256):
        from html import escape

        file_like_object = BytesIO(fnm) if not isinstance(fnm, str) else fnm
        wb = RAGFlowExcelParser._load_excel_to_workbook(file_like_object)
        tb_chunks = []

        def _fmt(v):
            if v is None:
                return ""
            return str(v).strip()

        for sheet_idx, sheetname in enumerate(wb.sheetnames):
            ws = wb[sheetname]
            try:
                rows = RAGFlowExcelParser._get_rows_limited(ws)
            except Exception as e:
                logging.warning(f"Skip sheet '{sheetname}' due to rows access error: {e}")
                continue

            if not rows:
                continue

            tb_rows_0 = "<tr>"
            for t in list(rows[0]):
                tb_rows_0 += f"<th>{escape(_fmt(t.value))}</th>"
            tb_rows_0 += "</tr>"
            col_max = max((len(r) for r in rows), default=1)

            # rows[0] is the header; split the remaining data rows into
            # ceil(n_data / chunk_rows) chunks. Using +1 here over-counts by one
            # when the data-row count is an exact multiple of chunk_rows and emits
            # a spurious header-only chunk.
            n_data_rows = len(rows) - 1
            if n_data_rows <= 0:
                # A template sheet holds only its header row. Emit it as a
                # captioned table instead of dropping the sheet, which is what
                # Go does (recordsToHTMLTableChunkList, nData == 0). Without
                # this the column schema of a blank template is lost.
                tb = f"<table><caption>{sheetname}</caption>" + tb_rows_0 + "</table>"
                tb_chunks.append((tb, (sheet_idx, 1, 1, 1, col_max)))
                continue
            for chunk_i in range((n_data_rows + chunk_rows - 1) // chunk_rows):
                row_start = 2 + chunk_i * chunk_rows
                row_end = min(1 + (chunk_i + 1) * chunk_rows, len(rows))
                tb = ""
                tb += f"<table><caption>{sheetname}</caption>"
                tb += tb_rows_0
                for r in list(rows[1 + chunk_i * chunk_rows : row_end]):
                    tb += "<tr>"
                    for i, c in enumerate(r):
                        if c.value is None:
                            tb += "<td></td>"
                        else:
                            tb += f"<td>{escape(_fmt(c.value))}</td>"
                    tb += "</tr>"
                tb += "</table>\n"
                # position: (sheet_idx 0-based, row_start, row_end, col_start, col_end)
                # for add_positions which increments the first component to 1-based.
                tb_chunks.append((tb, (sheet_idx, row_start, row_end, 1, col_max)))

        return tb_chunks

    def markdown(self, fnm):
        import pandas as pd

        file_like_object = BytesIO(fnm) if not isinstance(fnm, str) else fnm
        try:
            file_like_object.seek(0)
            df = pd.read_excel(file_like_object)
        except Exception as e:
            logging.warning(f"Parse spreadsheet error: {e}, trying to interpret as CSV file")
            df = RAGFlowExcelParser._read_csv(file_like_object)
        df = df.replace(r"^\s*$", "", regex=True)
        return df.to_markdown(index=False)

    def __call__(self, fnm):
        file_like_object = BytesIO(fnm) if not isinstance(fnm, str) else fnm
        wb = RAGFlowExcelParser._load_excel_to_workbook(file_like_object)

        res = []
        for sheet_idx, sheetname in enumerate(wb.sheetnames):
            ws = wb[sheetname]
            try:
                rows = RAGFlowExcelParser._get_rows_limited(ws)
            except Exception as e:
                logging.warning(f"Skip sheet '{sheetname}' due to rows access error: {e}")
                continue
            if not rows:
                continue
            ti = list(rows[0])
            for row_idx, r in enumerate(list(rows[1:]), start=2):
                fields = []
                col_min, col_max = None, None
                for i, c in enumerate(r):
                    if c.value is None or str(c.value).strip() == "":
                        continue
                    col = i + 1
                    col_min = col if col_min is None else min(col_min, col)
                    col_max = col if col_max is None else max(col_max, col)
                    # A blank header cell is not a label: str(None) is "None", which is truthy,
                    # so it defeats the separator guard below and lands "None：" in the chunk text.
                    t = str(ti[i].value) if i < len(ti) and ti[i].value is not None else ""
                    t += ("：" if t else "") + str(c.value)
                    fields.append(t)
                if not fields:
                    continue
                line = "; ".join(fields)
                if sheetname.lower().find("sheet") < 0:
                    line += " ——" + sheetname
                res.append((line, (sheet_idx, row_idx, row_idx, col_min or 1, col_max or 1)))
        return res

    @staticmethod
    def row_number(fnm, binary):
        if fnm.split(".")[-1].lower().find("xls") >= 0:
            wb = RAGFlowExcelParser._load_excel_to_workbook(BytesIO(binary))
            total = 0

            for sheetname in wb.sheetnames:
                try:
                    ws = wb[sheetname]
                    total += RAGFlowExcelParser._get_actual_row_count(ws)
                except Exception as e:
                    logging.warning(f"Skip sheet '{sheetname}' due to rows access error: {e}")
                    continue
            return total

        if fnm.split(".")[-1].lower() in ["csv", "txt"]:
            encoding = find_codec(binary)
            txt = binary.decode(encoding, errors="ignore")
            return len(txt.split("\n"))


if __name__ == "__main__":
    psr = RAGFlowExcelParser()
    psr(sys.argv[1])
