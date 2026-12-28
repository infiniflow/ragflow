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

package component

import (
	"strings"

	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
)

// Configuration keys consumed by the PDF backend routing layer. The wire
// format stays a map; these constants give the routing fields a single source
// of truth so a misspelled key is a compile-time error rather than a silent
// default.
const (
	keyParseMethod      = "parse_method"
	keyLayoutRecognizer = "layout_recognizer"
	keyPages            = "pages"
)

// pdfDispatchSetup is the normalized view of a parser setup used only by the
// routing layer. The original map is retained so the execution layer keeps
// reading every backend-specific field unchanged.
type pdfDispatchSetup struct {
	raw                      schema.ParserSetup
	Method, Layout           string
	MethodLower, LayoutLower string
}

func resolvePDFDispatchSetup(setup schema.ParserSetup) pdfDispatchSetup {
	method := getStringOr(setup, keyParseMethod, "")
	layout := getStringOr(setup, keyLayoutRecognizer, "")
	return pdfDispatchSetup{
		raw:         setup,
		Method:      method,
		Layout:      layout,
		MethodLower: strings.ToLower(strings.TrimSpace(method)),
		LayoutLower: strings.ToLower(strings.TrimSpace(layout)),
	}
}

// backendSelector is the shared selector view: layout_recognizer takes
// precedence over parse_method, with the latter as the legacy fallback.
type backendSelector struct {
	setup          pdfDispatchSetup
	explicitEngine string
	explicitRef    string
}

func newBackendSelector(setup schema.ParserSetup) backendSelector {
	s := backendSelector{setup: resolvePDFDispatchSetup(setup)}
	s.explicitEngine, s.explicitRef = monkeyOCRSelection(s.setup.Method, s.setup.Layout)
	return s
}

func (b backendSelector) method() string      { return b.setup.Method }
func (b backendSelector) methodLower() string { return b.setup.MethodLower }
func (b backendSelector) layoutLower() string { return b.setup.LayoutLower }

func (b backendSelector) candidate() string {
	if strings.TrimSpace(b.setup.Layout) != "" {
		return b.setup.Layout
	}
	return b.setup.Method
}

func (b backendSelector) isUUIDProbeCandidate() bool {
	candidate := b.candidate()
	return candidate != "" && !parser.IsPDFParseMethod(candidate)
}

// The engine is already known. Pass the ID to the authorized resolver even
// if a provider probe would fail. Names and composites keep their own routes.
func (b backendSelector) explicitPaddleOCRModelID() string {
	if b.methodLower() != "paddleocr" || !b.isUUIDProbeCandidate() || strings.Contains(b.setup.Layout, "@") {
		return ""
	}
	return strings.TrimSpace(b.setup.Layout)
}

// modelRef builds the model reference handed to a backend resolver. A
// selected engine keeps its reference even when empty. Inferred backends
// accept a resolved ID or a supported composite.
func (b backendSelector) modelRef(byUUID, uuidOnly bool) string {
	if b.explicitEngine != "" {
		return b.explicitRef
	}
	candidate := b.candidate()
	if byUUID {
		return candidate
	}
	if !uuidOnly && strings.Contains(candidate, "@") {
		return candidate
	}
	return ""
}

func isMonkeyOCREngine(s string) bool {
	return strings.EqualFold(s, "monkeyocr") || strings.EqualFold(s, "monkeyocrv2")
}

// An explicit MonkeyOCR engine owns its selector even if the model is
// unavailable. Inferring another engine here would bypass its resolver.
// layout_recognizer takes precedence over a composite in parse_method.
func monkeyOCRSelection(method, layout string) (engine, ref string) {
	method = strings.TrimSpace(method)
	engine = strings.ToLower(method[strings.LastIndexByte(method, '@')+1:])
	if !isMonkeyOCREngine(engine) {
		return "", ""
	}
	ref = strings.TrimSpace(layout)
	if strings.EqualFold(ref, engine) {
		ref = ""
	}
	if ref == "" && strings.Contains(method, "@") {
		ref = method
	}
	return engine, ref
}
