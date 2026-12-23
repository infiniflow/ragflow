//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

// Package pdftype provides PDF-specific types and re-exports shared types
// from the doctype package via Go type aliases.  Existing PDF parser code
// that imports this package continues to work without changes.
package pdftype

import doctype "ragflow/internal/deepdoc/parser/type"

// ── Re-export shared types via aliases ─────────────────────────────────────

type PipelineMetrics = doctype.PipelineMetrics
type ParseResult = doctype.ParseResult
type PageParseRequest = doctype.PageParseRequest
type PageParseResult = doctype.PageParseResult
type DLAPageRegions = doctype.DLAPageRegions
type TextChar = doctype.TextChar
type TextBox = doctype.TextBox
type Position = doctype.Position
type Section = doctype.Section
type TableItem = doctype.TableItem
type TableMatch = doctype.TableMatch
type TableBuilder = doctype.TableBuilder
type NoopTableBuilder = doctype.NoopTableBuilder
type TSRCell = doctype.TSRCell
type VHPageSpan = doctype.VHPageSpan
type DLARegion = doctype.DLARegion
type OCRBox = doctype.OCRBox
type OCRText = doctype.OCRText
type ParserConfig = doctype.ParserConfig
type DocAnalyzer = doctype.DocAnalyzer
type OCRAnalyzer = doctype.OCRAnalyzer
type Outline = doctype.Outline
type PDFEngine = doctype.PDFEngine
type Tokenizer = doctype.Tokenizer
type SampleFunc = doctype.SampleFunc
type Rectangular = doctype.Rectangular

// ── Re-export constants ────────────────────────────────────────────────────

const DlaDPI = doctype.DlaDPI
const DlaScale = doctype.DlaScale

const (
	LayoutTypeText        = doctype.LayoutTypeText
	LayoutTypeTable       = doctype.LayoutTypeTable
	LayoutTypeFigure      = doctype.LayoutTypeFigure
	LayoutTypeEquation    = doctype.LayoutTypeEquation
	LayoutTypeTitle       = doctype.LayoutTypeTitle
	LayoutTypeReference   = doctype.LayoutTypeReference
	LayoutTypeFooter      = doctype.LayoutTypeFooter
	LayoutTypeHeader      = doctype.LayoutTypeHeader
	DLALabelFigureCaption = doctype.DLALabelFigureCaption
	DLALabelTableCaption  = doctype.DLALabelTableCaption

	GarbageLayoutScoreThreshold = doctype.GarbageLayoutScoreThreshold
)

// ── Re-export functions and variables ──────────────────────────────────────

var (
	CollectFigures      = doctype.CollectFigures
	DefaultParserConfig = doctype.DefaultParserConfig
	IsCJK               = doctype.IsCJK
	HasCJK              = doctype.HasCJK
	GarbageLayoutTypes  = doctype.GarbageLayoutTypes
)
