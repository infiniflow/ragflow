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
	"testing"

	"ragflow/internal/dao"
	modelModule "ragflow/internal/entity/models"
)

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

// TestImageOCRCapabilityMatchesFrontend is the CI guard: every provider whose
// driver declares ImageOCREndpointResolver must appear in the selector, and
// every selector entry (except the local engine and the stored alias) must
// have a backend capability. This replaces the self-referential hand-written
// mapping with a real check against the catalog.
func TestImageOCRCapabilityMatchesFrontend(t *testing.T) {
	capable := make(map[string]bool)
	for _, p := range dao.GetModelProviderManager().Providers {
		if _, ok := p.ModelDriver.(modelModule.ImageOCREndpointResolver); ok {
			capable[p.Name] = true
		}
	}
	if len(capable) == 0 {
		t.Fatal("no provider declares ImageOCREndpointResolver")
	}

	frontend := make(map[string]bool)
	for _, name := range frontendImageOCRProviders(t) {
		frontend[name] = true
	}

	// DeepDoc is a local engine with no catalog driver; "Mistral OCR" is a
	// stored alias of the Mistral catalog provider.
	delete(frontend, "DeepDoc")
	delete(frontend, "Mistral OCR")

	for name := range capable {
		if !frontend[name] {
			t.Errorf("catalog provider %q supports image OCR but is absent from the selector", name)
		}
	}
	for name := range frontend {
		if !capable[name] {
			t.Errorf("selector offers %q but its driver is not an image OCR capability", name)
		}
	}
}
