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
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// imageOCRProviderToDriver maps the selector's provider names to the driver
// Name() they resolve to. Stored aliases (Mistral OCR) are listed separately
// so both names are covered without changing the stored provider_name.
var imageOCRProviderToDriver = map[string]string{
	"PaddleOCR":       "paddleocr",
	"PaddleOCR.local": "paddleocr.local",
	"MiniCPM-OCR":     "minicpm-ocr",
	"Mistral":         "mistral",
	"Mistral OCR":     "mistral",
	"SoMark":          "somark",
	"Unlimited-OCR-2": "unlimited_ocr",
	"302.AI":          "302ai",
	"BaiduYiyan":      "baiduyiyan",
	"GiteeAI":         "giteeai",
}

var imageOCRRemovedProviders = []string{"MinerU", "MinerU.Net", "MonkeyOCRv2", "Nace"}
var imageOCRRemovedDrivers = []string{"mineru", "mineru.net", "monkeyocrv2", "nace"}

func frontendImageOCRProviders(t *testing.T) []string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	path := filepath.Join(filepath.Dir(thisFile), "..", "..", "..", "web", "src", "pages", "agent", "form", "parser-form", "image-form-fields.tsx")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	block := regexp.MustCompile(`const ImageOcrProviders = \[([\s\S]*?)\];`).FindSubmatch(body)
	if len(block) != 2 {
		t.Fatal("ImageOcrProviders array not found")
	}
	matches := regexp.MustCompile(`'([^']+)'`).FindAllStringSubmatch(string(block[1]), -1)
	providers := make([]string, 0, len(matches))
	for _, m := range matches {
		providers = append(providers, m[1])
	}
	return providers
}

func TestImageOCRAllowlistExcludesProvidersWithoutImageExtraction(t *testing.T) {
	frontend := frontendImageOCRProviders(t)
	for _, removed := range imageOCRRemovedProviders {
		for _, p := range frontend {
			if p == removed {
				t.Errorf("frontend list still offers %q", removed)
			}
		}
	}
	for _, removed := range imageOCRRemovedDrivers {
		if _, ok := imageOCRDrivers[removed]; ok {
			t.Errorf("backend allowlist still admits driver %q", removed)
		}
	}
}

func TestImageOCRAllowlistBidirectionalCoverage(t *testing.T) {
	frontend := frontendImageOCRProviders(t)
	hasMistralOCR := false
	for _, provider := range frontend {
		if provider == "DeepDoc" {
			continue // local engine, no driver
		}
		if provider == "Mistral OCR" {
			hasMistralOCR = true
		}
		driver, ok := imageOCRProviderToDriver[provider]
		if !ok {
			t.Errorf("frontend provider %q has no mapping", provider)
			continue
		}
		if _, ok := imageOCRDrivers[strings.ToLower(driver)]; !ok {
			t.Errorf("frontend provider %q maps to %q which is absent from backend allowlist", provider, driver)
		}
	}
	if !hasMistralOCR {
		t.Error(`frontend list is missing the stored alias "Mistral OCR"`)
	}
	covered := make(map[string]bool)
	for _, driver := range imageOCRProviderToDriver {
		covered[strings.ToLower(driver)] = true
	}
	for driver := range imageOCRDrivers {
		if !covered[driver] {
			t.Errorf("backend driver %q is not covered by any frontend provider", driver)
		}
	}
}
