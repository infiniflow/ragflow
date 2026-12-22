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
	"context"
	"fmt"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// tenantPolicy and refMode carry the per-backend differences that used to be
// buried in six near-identical branches.
type tenantPolicy uint8

const (
	tenantIgnore  tenantPolicy = iota // no tenant check
	tenantRequire                     // fail when tenant is empty
	tenantSkip                        // skip the whole branch when tenant is empty
)

type refMode uint8

const (
	refUUIDOrComposite refMode = iota // forward a resolved UUID or a composite selector
	refUUIDOnly                       // forward only a resolved UUID
)

type dispatchArgs struct {
	ctx      context.Context
	db       *gorm.DB
	filename string
	binary   []byte
	tenantID string
	setup    schema.ParserSetup
	modelRef string
}

type backendDispatch func(dispatchArgs) (parser.ParseResult, bool, error)

// pdfBackend is the single description of a dedicated OCR backend: how it is
// recognized, how its model is probed, its tenant/modelRef policy, and the
// adapter that runs it. Adding a backend is one table entry plus one wrapper.
type pdfBackend struct {
	name             string
	tenantLabel      string
	logName          string
	match            func(backendSelector) bool
	probe            func(context.Context, *gorm.DB, string, string) bool
	probeNeedsTenant bool
	tenantPolicy     tenantPolicy
	refMode          refMode
	soft             bool
	dispatch         backendDispatch
}

// dedicatedBackends order is the priority chain. It stays a var so an
// extension can append its own backend without editing the dispatch logic.
// Probe closures read the package seams at call time (not at init time) so
// injected replacements remain effective.
var dedicatedBackends = []pdfBackend{
	{
		name: "monkeyocrv2",
		match: func(s backendSelector) bool {
			return strings.EqualFold(strings.TrimSpace(s.method()), "monkeyocrv2") ||
				selectorNamesParser(s.layoutLower(), true, parserPrefix("monkeyocrv2"))
		},
		probe: func(ctx context.Context, db *gorm.DB, tenantID, selector string) bool {
			return isMonkeyOCRv2LayoutModelID(ctx, db, tenantID, selector)
		},
		probeNeedsTenant: true,
		tenantPolicy:     tenantIgnore,
		refMode:          refUUIDOrComposite,
		dispatch:         runMonkeyOCRv2,
	},
	{
		name:    "unlimited-ocr-2",
		logName: "Unlimited-OCR-2",
		match: func(s backendSelector) bool {
			return s.methodLower() == "unlimited-ocr-2" || s.methodLower() == "unlimited-ocr" || s.methodLower() == "unlimited_ocr" ||
				selectorNamesParser(s.methodLower(), false, parserPrefix("unlimited-ocr")) ||
				selectorNamesParser(s.layoutLower(), true, func(segment string) bool {
					return strings.Contains(strings.ReplaceAll(segment, "_", "-"), "unlimited-ocr")
				})
		},
		probe: func(ctx context.Context, db *gorm.DB, tenantID, selector string) bool {
			return isUnlimitedOCRLayoutModelID(ctx, db, tenantID, selector)
		},
		probeNeedsTenant: true,
		tenantPolicy:     tenantIgnore,
		refMode:          refUUIDOrComposite,
		dispatch:         runUnlimitedOCR,
	},
	{
		name:        "mineru",
		tenantLabel: "MinerU",
		logName:     "MinerU",
		match: func(s backendSelector) bool {
			return s.methodLower() == "mineru" ||
				selectorNamesParser(s.methodLower(), false, parserPrefix("mineru")) ||
				selectorNamesParser(s.layoutLower(), true, parserPrefix("mineru"))
		},
		probe: func(ctx context.Context, db *gorm.DB, tenantID, selector string) bool {
			return isMinerULayoutModelID(ctx, db, tenantID, selector)
		},
		probeNeedsTenant: false,
		tenantPolicy:     tenantRequire,
		refMode:          refUUIDOrComposite,
		dispatch:         runMinerU,
	},
	{
		name:        "monkeyocr",
		tenantLabel: "MonkeyOCR",
		logName:     "MonkeyOCR",
		match: func(s backendSelector) bool {
			return isMonkeyOCRPDFSelector(s.method(), s.layoutLower())
		},
		probe: func(ctx context.Context, db *gorm.DB, tenantID, selector string) bool {
			return isMonkeyOCRLayoutModelID(ctx, db, tenantID, selector)
		},
		probeNeedsTenant: false,
		tenantPolicy:     tenantRequire,
		refMode:          refUUIDOrComposite,
		dispatch:         runMonkeyOCR,
	},
	{
		name:        "paddleocr",
		tenantLabel: "PaddleOCR",
		match: func(s backendSelector) bool {
			return s.methodLower() == "paddleocr" ||
				selectorNamesParser(s.layoutLower(), true, parserPrefix("paddleocr"))
		},
		probe: func(ctx context.Context, db *gorm.DB, tenantID, selector string) bool {
			return isPaddleOCRLayoutModelID(ctx, db, tenantID, selector)
		},
		probeNeedsTenant: false,
		tenantPolicy:     tenantRequire,
		refMode:          refUUIDOnly,
		dispatch:         runPaddleOCR,
	},
	{
		name: "somark",
		match: func(s backendSelector) bool {
			return s.methodLower() == "somark" ||
				selectorNamesParser(s.layoutLower(), true, parserPrefix("somark"))
		},
		probe: func(ctx context.Context, db *gorm.DB, tenantID, selector string) bool {
			return isSoMarkLayoutModelID(ctx, db, tenantID, selector)
		},
		probeNeedsTenant: true,
		tenantPolicy:     tenantSkip,
		refMode:          refUUIDOrComposite,
		soft:             true,
		dispatch:         runSoMark,
	},
	{
		name: "oxr",
		match: func(s backendSelector) bool {
			return s.methodLower() == "oxr" ||
				selectorNamesParser(s.layoutLower(), true, parserPrefix("oxr"))
		},
		probe: func(ctx context.Context, db *gorm.DB, tenantID, selector string) bool {
			return isOXRLayoutModelID(ctx, db, tenantID, selector)
		},
		probeNeedsTenant: true,
		tenantPolicy:     tenantSkip,
		refMode:          refUUIDOrComposite,
		soft:             true,
		dispatch:         runOXR,
	},
}

type dedicatedSelection struct {
	backend  *pdfBackend
	modelRef string
}

// selectDedicatedBackend is a pure routing decision: no HTTP, no result
// production. It returns the first matching backend and its modelRef.
func selectDedicatedBackend(ctx context.Context, db *gorm.DB, tenantID string, setup schema.ParserSetup) *dedicatedSelection {
	selector := newBackendSelector(setup)
	for i := range dedicatedBackends {
		backend := &dedicatedBackends[i]
		matched := backend.match(selector)
		byUUID := false
		if !matched && (!backend.probeNeedsTenant || tenantID != "") && selector.isUUIDProbeCandidate() {
			byUUID = backend.probe(ctx, db, tenantID, selector.candidate())
		}
		if !matched && !byUUID {
			continue
		}
		if backend.tenantPolicy == tenantSkip && tenantID == "" {
			continue
		}
		if backend.logName != "" {
			common.Info("pdf vision dispatch: "+backend.logName+" branch matched",
				zap.String("parse_method", selector.method()),
				zap.String("layout_recognizer", selector.setup.Layout),
				zap.String("tenant_id", tenantID))
		}
		return &dedicatedSelection{
			backend:  backend,
			modelRef: selector.modelRef(byUUID, backend.refMode == refUUIDOnly),
		}
	}
	return nil
}

func runDedicated(ctx context.Context, db *gorm.DB, filename string, binary []byte, tenantID string, setup schema.ParserSetup, sel *dedicatedSelection) (parser.ParseResult, bool, error) {
	backend := sel.backend
	if backend.tenantPolicy == tenantRequire && tenantID == "" {
		return parser.ParseResult{}, true, fmt.Errorf("parser: %s requires tenant_id", backend.tenantLabel)
	}
	return backend.dispatch(dispatchArgs{
		ctx: ctx, db: db, filename: filename, binary: binary,
		tenantID: tenantID, setup: setup, modelRef: sel.modelRef,
	})
}

// The wrappers only adapt each backend's concrete signature. They preserve
// the original error/result semantics exactly — some backends return the
// result alongside an error, others return an empty result on error.
func runMonkeyOCRv2(a dispatchArgs) (parser.ParseResult, bool, error) {
	res, err := dispatchMonkeyOCRv2PDF(a.ctx, a.db, a.filename, a.binary, a.tenantID, a.setup, a.modelRef)
	return res, true, err
}

func runUnlimitedOCR(a dispatchArgs) (parser.ParseResult, bool, error) {
	res, err := dispatchUnlimitedOCR2PDF(a.ctx, a.db, a.filename, a.binary, a.tenantID, a.setup, a.modelRef)
	if err != nil {
		return parser.ParseResult{}, true, err
	}
	return res, true, nil
}

func runMinerU(a dispatchArgs) (parser.ParseResult, bool, error) {
	res, err := dispatchMinerUPDF(a.ctx, a.db, a.filename, a.binary, a.tenantID, a.setup, a.modelRef)
	if err != nil {
		return parser.ParseResult{}, true, err
	}
	return res, true, nil
}

func runMonkeyOCR(a dispatchArgs) (parser.ParseResult, bool, error) {
	res, err := dispatchMonkeyOCRPDF(a.ctx, a.db, a.filename, a.binary, a.tenantID, a.setup, a.modelRef)
	return res, true, err
}

func runPaddleOCR(a dispatchArgs) (parser.ParseResult, bool, error) {
	res, err := dispatchPaddleOCRPdf(a.ctx, a.db, a.filename, a.binary, a.tenantID, a.setup, a.modelRef)
	if err != nil {
		return parser.ParseResult{}, true, err
	}
	return res, true, nil
}

func runSoMark(a dispatchArgs) (parser.ParseResult, bool, error) {
	return dispatchSoMarkPDF(a.ctx, a.db, a.filename, a.binary, a.tenantID, a.setup, a.modelRef)
}

func runOXR(a dispatchArgs) (parser.ParseResult, bool, error) {
	return dispatchOXRPDF(a.ctx, a.db, a.filename, a.binary, a.tenantID, a.setup, a.modelRef)
}

type visionKind uint8

const (
	visionNone visionKind = iota
	visionSelectedOCR
	visionXiaomiBypass
	visionGeneric
)

type visionSelection struct {
	kind     visionKind
	modelID  string
	provider string
}

// resolveVisionBackend decides the generic leg only after no dedicated
// backend handled the request. It is a decision, not an execution.
func resolveVisionBackend(ctx context.Context, db *gorm.DB, tenantID string, setup schema.ParserSetup) *visionSelection {
	modelID, useVision := resolvePDFVisionModelID(setup)
	if !useVision {
		return nil
	}
	if provider := selectedPDFOCRProvider(ctx, db, tenantID, modelID); provider != "" {
		if provider == "XiaomiOCR" {
			return &visionSelection{kind: visionXiaomiBypass, modelID: modelID}
		}
		return &visionSelection{kind: visionSelectedOCR, modelID: modelID, provider: provider}
	}
	return &visionSelection{kind: visionGeneric, modelID: modelID}
}

func runVision(ctx context.Context, db *gorm.DB, filename string, binary []byte, tenantID string, setup schema.ParserSetup, sel *visionSelection) (parser.ParseResult, bool, error) {
	switch sel.kind {
	case visionXiaomiBypass:
		return parser.ParseResult{}, false, nil
	case visionSelectedOCR:
		res, err := dispatchSelectedOCRPDF(ctx, db, filename, binary, tenantID, sel.modelID, sel.provider, setup)
		return res, true, err
	case visionGeneric:
		if tenantID == "" {
			return parser.ParseResult{}, true, fmt.Errorf(
				`parser: pdf parse_method %q requires tenant_id to resolve VLM model`, sel.modelID)
		}
		pages, err := utility.NormalizePDFPages(setup[keyPages])
		if err != nil {
			return parser.ParseResult{}, true, fmt.Errorf("parser: pdf vision pages: %w", err)
		}
		res, err := dispatchPDFVision(ctx, db, filename, binary, tenantID, sel.modelID, pages)
		if err != nil {
			return parser.ParseResult{}, true, err
		}
		return res, true, nil
	}
	return parser.ParseResult{}, false, nil
}
