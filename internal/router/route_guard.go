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

package router

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
)

func routeKey(method, routePath string) string {
	return strings.ToUpper(method) + " " + routePath
}

// isDocsRoute returns true only for the exact OpenAPI documentation endpoints.
func isDocsRoute(method, routePath string) bool {
	return strings.EqualFold(method, http.MethodGet) &&
		(routePath == "/openapi.json" || routePath == "/docs")
}

// ValidateRouteBudget enforces that:
//  1. Every newly added route uses RegisterTypedRoute (not an uncontracted raw Gin route).
//  2. Every entry in baseline still corresponds to an existing, unmigrated route (ratchet).
func ValidateRouteBudget(engine *gin.Engine, contracted, baseline map[string]bool) error {
	registered := make(map[string]bool)
	var uncontracted []string
	var migratedInBaseline []string

	for _, ri := range engine.Routes() {
		if isDocsRoute(ri.Method, ri.Path) {
			continue
		}
		key := routeKey(ri.Method, ri.Path)
		registered[key] = true

		inContracted := contracted[key]
		inBaseline := baseline[key]

		switch {
		case inContracted && inBaseline:
			migratedInBaseline = append(migratedInBaseline, key)
		case !inContracted && !inBaseline:
			uncontracted = append(uncontracted, key)
		}
	}

	var removedFromEngine []string
	for key := range baseline {
		if !registered[key] {
			removedFromEngine = append(removedFromEngine, key)
		}
	}

	if len(uncontracted) == 0 && len(migratedInBaseline) == 0 && len(removedFromEngine) == 0 {
		return nil
	}

	sort.Strings(uncontracted)
	sort.Strings(migratedInBaseline)
	sort.Strings(removedFromEngine)

	var b strings.Builder
	b.WriteString("route contract budget violation:")
	if len(uncontracted) > 0 {
		fmt.Fprintf(&b, "\n  new undocumented routes (register with RegisterTypedRoute): %s", strings.Join(uncontracted, ", "))
	}
	if len(migratedInBaseline) > 0 {
		fmt.Fprintf(&b, "\n  migrated routes still listed in LegacyRoutesBaseline (remove them): %s", strings.Join(migratedInBaseline, ", "))
	}
	if len(removedFromEngine) > 0 {
		fmt.Fprintf(&b, "\n  removed routes still listed in LegacyRoutesBaseline (remove them): %s", strings.Join(removedFromEngine, ", "))
	}
	return fmt.Errorf("%s", b.String())
}
