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

//go:build cgo

package native

import (
	"encoding/json"
	"fmt"
	"os"
)

// SessionBudget holds calibrated per-model session counts.
type SessionBudget struct {
	DLA, TSR, DET, REC                                 int
	DLAIdleKeep, TSRIdleKeep, DETIdleKeep, RECIdleKeep int
	// MaxConcurrentInference is the measured safe global gate K from the
	// mixed-load ramp. Zero means the budget file predates that field.
	MaxConcurrentInference int
}

// sessionBudgetFile is the JSON written by tools/scripts/calibrate_session_budget.py:
// {"models": {"dla": {"saturation": N}, "tsr": {...},
//
//	"ocr_det": {...}, "ocr_rec": {...}}}
type sessionBudgetFile struct {
	MaxConcurrentInference int `json:"max_concurrent_inference"`
	Models                 map[string]struct {
		Saturation int `json:"saturation"`
		IdleKeep   int `json:"idle_keep"`
	} `json:"models"`
}

// LoadSessionBudget reads a calibration result. Missing or malformed files are
// errors so the caller can distinguish "no calibration" from "bad calibration".
func LoadSessionBudget(path string) (SessionBudget, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return SessionBudget{}, fmt.Errorf("read session budget %s: %w", path, err)
	}
	var f sessionBudgetFile
	if err := json.Unmarshal(data, &f); err != nil {
		return SessionBudget{}, fmt.Errorf("parse session budget %s: %w", path, err)
	}
	b := SessionBudget{
		MaxConcurrentInference: f.MaxConcurrentInference,
		DLA:                    f.Models["dla"].Saturation,
		TSR:                    f.Models["tsr"].Saturation,
		DET:                    f.Models["ocr_det"].Saturation,
		REC:                    f.Models["ocr_rec"].Saturation,
		DLAIdleKeep:            f.Models["dla"].IdleKeep,
		TSRIdleKeep:            f.Models["tsr"].IdleKeep,
		DETIdleKeep:            f.Models["ocr_det"].IdleKeep,
		RECIdleKeep:            f.Models["ocr_rec"].IdleKeep,
	}
	return b, nil
}

// TotalSessions is the sum of per-model session quotas; used as the inference
// gate K so the gate admits at most as many concurrent Runs as there are
// supplyable sessions.
func (b SessionBudget) TotalSessions() int {
	return b.DLA + b.TSR + b.DET + b.REC
}

// ApplySessionBudget installs calibrated idle-session caps on the model pools.
// A zero entry means "not calibrated" and is skipped. DLA and TSR have separate
// pools so each receives its own measured quota.
// Default per-type idle keeps: sessions retained under backpressure
// force-pruning. Overridable per model via the budget JSON "idle_keep" field.
// DLA keeps most (large, expensive sessions); others keep fewer so the janitor
// can actually free arenas at high water.
const (
	defaultDLAIdleKeep = 6
	defaultTSRIdleKeep = 2
	defaultDETIdleKeep = 2
	defaultRECIdleKeep = 2
)

func idleKeepOrDefault(override, def int) int {
	if override > 0 {
		return override
	}
	return def
}

func ApplySessionBudget(b SessionBudget) {
	if b.DLA > 0 {
		dlaSessions.SetMaxFree(b.DLA)
		dlaSessions.SetIdleKeep(idleKeepOrDefault(b.DLAIdleKeep, defaultDLAIdleKeep))
	}
	if b.TSR > 0 {
		tsrSessions.SetMaxFree(b.TSR)
		tsrSessions.SetIdleKeep(idleKeepOrDefault(b.TSRIdleKeep, defaultTSRIdleKeep))
	}
	if b.DET > 0 {
		detSessions.SetMaxFree(b.DET)
		detSessions.SetIdleKeep(idleKeepOrDefault(b.DETIdleKeep, defaultDETIdleKeep))
	}
	if b.REC > 0 {
		recSessions.SetMaxFree(b.REC)
		recSessions.SetIdleKeep(idleKeepOrDefault(b.RECIdleKeep, defaultRECIdleKeep))
	}
}

// snapshotPoolMaxFree captures current caps (test helper for restore).
func snapshotPoolMaxFree() map[string]int {
	return map[string]int{
		"dla": int(dlaSessions.maxFree.Load()),
		"tsr": int(tsrSessions.maxFree.Load()),
		"det": int(detSessions.maxFree.Load()),
		"rec": int(recSessions.maxFree.Load()),
	}
}

// restorePoolMaxFree returns a cleanup func restoring the captured caps.
func restorePoolMaxFree(saved map[string]int) func() {
	return func() {
		if v, ok := saved["dla"]; ok {
			dlaSessions.SetMaxFree(v)
		}
		if v, ok := saved["tsr"]; ok {
			tsrSessions.SetMaxFree(v)
		}
		if v, ok := saved["det"]; ok {
			detSessions.SetMaxFree(v)
		}
		if v, ok := saved["rec"]; ok {
			recSessions.SetMaxFree(v)
		}
	}
}
