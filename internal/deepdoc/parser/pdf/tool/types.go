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

package tool

// BatchResult stores per-PDF pipeline stage output.
type BatchResult struct {
	File          string  `json:"file"`
	Pages         int     `json:"pages"`
	Chars         int     `json:"chars"`
	BoxesInitial  int     `json:"boxes_initial"`
	BoxesTextMerg int     `json:"boxes_text_merge"`
	BoxesVertMerg int     `json:"boxes_vertical_merge"`
	Sections      int     `json:"sections"`
	TSTables      int     `json:"tsr_tables,omitempty"`
	TextLen       int     `json:"text_len"`
	TimeS         float64 `json:"time_s"`
	Error         string  `json:"error,omitempty"`
}

// PyResult holds per-PDF stage counts from a reference parity dump.
type PyResult struct {
	File           string  `json:"file"`
	Pages          int     `json:"pages"`
	Chars          int     `json:"chars"`
	BoxesInitial   int     `json:"boxes_initial"`
	BoxesTextMerge int     `json:"boxes_text_merge"`
	BoxesVertMerge int     `json:"boxes_vertical_merge"`
	Sections       int     `json:"sections"`
	Tables         int     `json:"tables"`
	TextLen        int     `json:"text_len"`
	IsEnglish      *bool   `json:"is_english"`
	TimeS          float64 `json:"time_s"`
	Error          string  `json:"error,omitempty"`
}

// RealPDFResult holds per-PDF stats for Go vs Python comparison.
type RealPDFResult struct {
	File     string `json:"file"`
	Pages    int    `json:"pages"`
	Chars    int    `json:"chars"`
	Sections int    `json:"sections"`
	TextLen  int    `json:"text_len"`
	Error    string `json:"error,omitempty"`
}

// TLogger is a minimal interface for logging in comparison functions.
type TLogger interface {
	Logf(format string, args ...any)
	Errorf(format string, args ...any)
	Fatalf(format string, args ...any)
	Skipf(format string, args ...any)
}
