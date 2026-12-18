#
#  Copyright 2025 The InfiniFlow Authors. All Rights Reserved.
#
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

"""Header width must follow the content the table parser actually consumes.

Excel records a style applied to a far column in the sheet ``<dimension>`` tag
even when no value is written there. openpyxl materialises a cell object for
every column that tag declares, so a four-column sheet can produce 16384 cells
per row. Header parsing used to name every one of those cells, turning the
dataset's field_map/table_column_names into thousands of ``Column_N`` entries.

The width is bounded by real content: cell values, populated merged spans
(header and row extraction resolve every cell of a merge from its anchor),
and single-cell images (the table parser places their description into the
anchored row/column).

The helpers are extracted from the source with ``ast`` so the tests do not
pull in rag.app.table's tokenizer/LLM import chain.
"""

from __future__ import annotations

import ast
import logging
from collections import Counter
from io import BytesIO
from pathlib import Path

import pandas as pd
import pytest

openpyxl = pytest.importorskip("openpyxl")
from openpyxl import Workbook, load_workbook
from openpyxl.drawing.image import Image as XLImage
from openpyxl.styles import PatternFill

pytestmark = pytest.mark.p2

GHOST_COLUMN = 16384


def _load_excel_parser_class():
    """Extract RAGFlowExcelParser's read-layer helpers from the source."""
    src_path = Path(__file__).resolve().parents[4] / "deepdoc" / "parser" / "excel_parser.py"
    tree = ast.parse(src_path.read_text(encoding="utf-8"))

    cls_node = next(node for node in tree.body if isinstance(node, ast.ClassDef) and node.name == "RAGFlowExcelParser")
    wanted = {
        "_image_cell_span",
        "_extract_images_from_worksheet",
        "_get_actual_row_count",
        "_get_actual_column_count",
        "_get_rows_limited",
    }
    nodes = [n for n in cls_node.body if isinstance(n, ast.FunctionDef) and n.name in wanted]
    assert {n.name for n in nodes} == wanted, f"missing methods: {wanted - {n.name for n in nodes}}"

    ns = {"logging": logging, "LazyImage": lambda data: ("lazy", data)}
    exec(compile(ast.Module(body=nodes, type_ignores=[]), str(src_path), "exec"), ns)  # noqa: S102 - exec'ing AST-extracted methods from our own source
    cls = type("RAGFlowExcelParser", (), {name: staticmethod(ns[name]) for name in wanted})
    ns["RAGFlowExcelParser"] = cls
    return cls


RAGFlowExcelParser = _load_excel_parser_class()


def _load_excel_class():
    """Extract the table parser's Excel class, binding the read-layer helpers."""
    src_path = Path(__file__).resolve().parents[4] / "rag" / "app" / "table.py"
    tree = ast.parse(src_path.read_text(encoding="utf-8"))

    dedup_node = next(node for node in tree.body if isinstance(node, ast.FunctionDef) and node.name == "_deduplicate_column_names")
    cls_node = next(node for node in tree.body if isinstance(node, ast.ClassDef) and node.name == "Excel")
    wanted = {
        "__call__",
        "_parse_headers",
        "_has_complex_header_structure",
        "_row_looks_like_header",
        "_used_column_count",
        "_parse_simple_headers",
        "_parse_multi_level_headers",
        "_detect_header_rows",
        "_looks_like_header",
        "_looks_like_data",
        "_build_hierarchical_headers",
        "_is_valid_header_part",
        "_get_merged_cell_value",
        "_extract_row_data",
        "_get_inherited_value",
        "_is_empty_row",
    }
    nodes = [n for n in cls_node.body if isinstance(n, (ast.FunctionDef, ast.AsyncFunctionDef)) and n.name in wanted]
    assert {n.name for n in nodes} == wanted, f"missing methods: {wanted - {n.name for n in nodes}}"

    def _stub_vision_descriptions(*args, **kwargs):
        images = kwargs.get("images") or (args[0] if args else [])
        return [((None, ["image description"]),) for _ in images]

    ns = {
        "logging": logging,
        "BytesIO": BytesIO,
        "pd": pd,
        "Counter": Counter,
        "MAXIMUM_TASK_PAGE_NUMBER": 1 << 60,
        "vision_figure_parser_figure_xlsx_wrapper": _stub_vision_descriptions,
    }
    body = [dedup_node, *nodes]
    exec(compile(ast.Module(body=body, type_ignores=[]), str(src_path), "exec"), ns)  # noqa: S102 - own source
    attrs = {name: ns[name] for name in wanted}
    attrs.update(
        {
            "_load_excel_to_workbook": staticmethod(lambda file_like: load_workbook(file_like, data_only=True)),
            "_extract_images_from_worksheet": staticmethod(RAGFlowExcelParser._extract_images_from_worksheet),
            "_get_actual_row_count": staticmethod(RAGFlowExcelParser._get_actual_row_count),
            "_get_actual_column_count": staticmethod(RAGFlowExcelParser._get_actual_column_count),
            "_get_rows_limited": staticmethod(RAGFlowExcelParser._get_rows_limited),
        }
    )
    cls = type("Excel", (), attrs)
    ns["Excel"] = cls
    return cls


Excel = _load_excel_class()


def _workbook_with_ghost_style(rows_of_data=None):
    """Build a 4-column sheet whose dimension is inflated by a far-column style."""
    wb = Workbook()
    ws = wb.active
    for row in rows_of_data or [
        ["ID", "Name", "Amount", "Status"],
        ["A-1", "alice", "10", "paid"],
        ["A-2", "bob", "20", "pending"],
    ]:
        ws.append(row)
    ws.cell(row=ws.max_row, column=GHOST_COLUMN).fill = PatternFill(fill_type="solid", fgColor="FFFF00")
    return ws


def _workbook_bytes(wb):
    buf = BytesIO()
    wb.save(buf)
    return buf.getvalue()


def _parse_workbook(wb):
    events = []
    res, tables = Excel()(
        "sheet.xlsx",
        binary=_workbook_bytes(wb),
        callback=lambda progress, msg="": events.append((progress, msg)),
        lang="English",
    )
    return res, tables


def test_rows_limited_bounds_width_to_used_columns():
    """The read layer must not materialise declared-but-empty columns."""
    ws = _workbook_with_ghost_style()

    rows = RAGFlowExcelParser._get_rows_limited(ws)

    assert len(rows) == 3
    assert all(len(row) == 4 for row in rows)


def test_rows_limited_keeps_trailing_data_column_with_blank_header():
    ws = Workbook().active
    ws["A1"] = "ID"
    ws["B1"] = "Name"
    ws["A2"] = "A-1"
    ws["B2"] = "alice"
    ws["C2"] = "orphan"

    rows = RAGFlowExcelParser._get_rows_limited(ws)

    assert len(rows[0]) == 3


def test_rows_limited_returns_empty_for_blank_sheet():
    assert RAGFlowExcelParser._get_rows_limited(Workbook().active) == []


def test_ghost_columns_are_not_named():
    ws = _workbook_with_ghost_style()
    rows = list(ws.iter_rows())

    # Precondition: openpyxl really does materialise the inflated width.
    assert len(rows[0]) == GHOST_COLUMN

    headers, header_rows = Excel()._parse_simple_headers(ws, rows)

    assert header_rows == 1
    assert headers == ["ID", "Name", "Amount", "Status"]


def test_blank_cells_inside_used_range_keep_placeholder_names():
    """A gap between real columns must not shift later columns left (PR #9225)."""
    ws = Workbook().active
    ws["A1"] = "ID"
    ws["C1"] = "Status"
    ws["A2"] = "A-1"
    ws["C2"] = "paid"

    headers, _ = Excel()._parse_simple_headers(ws, list(ws.iter_rows()))

    assert headers == ["ID", "Column_2", "Status"]


def test_trailing_column_with_data_below_blank_header_is_kept():
    """Bounding by the header row alone would drop a real column."""
    ws = Workbook().active
    ws["A1"] = "ID"
    ws["B1"] = "Name"
    ws["A2"] = "A-1"
    ws["B2"] = "alice"
    ws["C2"] = "orphan"  # value present, header cell empty

    headers, _ = Excel()._parse_simple_headers(ws, list(ws.iter_rows()))

    assert headers == ["ID", "Name", "Column_3"]


def test_hierarchical_headers_are_bounded_by_used_range():
    ws = _workbook_with_ghost_style()
    rows = list(ws.iter_rows())

    headers = Excel()._build_hierarchical_headers(ws, rows, 1)

    assert headers == ["ID", "Name", "Amount", "Status"]


def test_used_column_count_ignores_whitespace_only_cells():
    ws = Workbook().active
    ws["A1"] = "ID"
    ws["B1"] = "   "
    ws["A2"] = "A-1"

    assert Excel()._used_column_count(ws) == 1


def test_rows_limited_includes_populated_merged_span():
    """A populated merge spanning B:C makes C a real parsed column."""
    ws = Workbook().active
    ws["A1"] = "ID"
    ws["B1"] = "Name"
    ws["A2"] = "A-1"
    ws["B2"] = "alice"
    ws.merge_cells("B2:C2")

    rows = RAGFlowExcelParser._get_rows_limited(ws)

    assert all(len(row) == 3 for row in rows)


def test_workbook_parser_keeps_populated_merge_span_column():
    """Data merged across B:C must survive to row extraction, not stop at B."""
    wb = Workbook()
    ws = wb.active
    ws["A1"] = "ID"
    ws["B1"] = "Name"
    ws["A2"] = "1"
    ws["B2"] = "2"
    ws["A3"] = "3"
    ws["B3"] = "4"
    ws.merge_cells("B3:C3")

    res, tables = _parse_workbook(wb)

    assert tables == []
    assert len(res) == 1
    df = res[0]
    assert list(df.columns) == ["ID", "Name", "Column_3"]
    assert df.iloc[1].tolist() == ["3", "4", "4"]


def test_workbook_parser_keeps_populated_merge_span_with_two_header_rows():
    """Merged header and data spans spanning B:C are resolved from anchors."""
    wb = Workbook()
    ws = wb.active
    ws["A1"] = "ID"
    ws["B1"] = "Name"
    ws.merge_cells("B1:C1")
    ws["A2"] = "Item"
    ws["B2"] = "Detail"
    ws["A3"] = "1"
    ws["B3"] = "2"
    ws.merge_cells("B3:C3")

    res, tables = _parse_workbook(wb)

    assert tables == []
    assert len(res) == 1
    df = res[0]
    assert list(df.columns) == ["ID-Item", "Name-Detail", "Name"]
    assert df.iloc[0].tolist() == ["1", "2", "2"]


def test_rows_limited_includes_single_cell_image_column():
    image = pytest.importorskip("PIL.Image")
    wb = Workbook()
    ws = wb.active
    ws["A1"] = "ID"
    ws["B1"] = "Name"
    ws["A2"] = "A-1"
    ws["B2"] = "alice"
    img_bytes = BytesIO()
    image.new("RGB", (10, 10), "white").save(img_bytes, format="PNG")
    img_bytes.seek(0)
    ws.add_image(XLImage(img_bytes), "C2")
    ws = load_workbook(BytesIO(_workbook_bytes(wb)), data_only=True).active

    rows = RAGFlowExcelParser._get_rows_limited(ws)

    assert all(len(row) == 3 for row in rows)


def test_workbook_parser_places_single_cell_image_in_trailing_blank_header_column():
    image = pytest.importorskip("PIL.Image")
    wb = Workbook()
    ws = wb.active
    ws["A1"] = "ID"
    ws["B1"] = "Name"
    ws["A2"] = "A-1"
    ws["B2"] = "alice"
    img_bytes = BytesIO()
    image.new("RGB", (10, 10), "white").save(img_bytes, format="PNG")
    img_bytes.seek(0)
    ws.add_image(XLImage(img_bytes), "C2")

    res, tables = _parse_workbook(wb)

    assert tables == []
    assert len(res) == 1
    df = res[0]
    assert list(df.columns) == ["ID", "Name", "Column_3"]
    assert df.iloc[0]["Column_3"] == "image description"
