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

//go:build desktop

package filesystem

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const connectorSettingValidationTimeout = 7 * time.Second

func stringConfig(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

func configBoolDefault(value any, fallback bool) bool {
	if value == nil {
		return fallback
	}
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	}
	return fallback
}

func configInt(value any, fallback int) int {
	switch typed := value.(type) {
	case int:
		if typed > 0 {
			return typed
		}
	case int64:
		if typed > 0 {
			return int(typed)
		}
	case float64:
		if typed > 0 {
			return int(typed)
		}
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(typed)); err == nil && parsed > 0 {
			return parsed
		}
	}
	return fallback
}

// SourceRules resolves the source's filter options once with a single parser so
// the scanner, preview, watcher and API handlers apply identical rules.
func SourceRules(config map[string]any) (recursive bool, ignore []string, respectGitignore, allowHidden bool) {
	recursive = configBoolDefault(config["recursive"], true)
	ignore = FilesystemIgnoreList(config)
	respectGitignore = configBoolDefault(config["respect_gitignore"], true)
	allowHidden = configBoolDefault(config["allow_hidden"], false)
	return recursive, ignore, respectGitignore, allowHidden
}
