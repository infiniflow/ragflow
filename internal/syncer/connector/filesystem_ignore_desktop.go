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

package connector

import (
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
)

// DefaultFilesystemIgnore returns the built-in directory and junk patterns
// skipped by a new desktop local folder source. Pruning happens during walk so
// none of these trees are ever descended into, statted per file or hashed.
func DefaultFilesystemIgnore() []string {
	return []string{
		"node_modules", ".git", ".hg", ".svn",
		"target", "dist", "build", ".venv", "venv", "__pycache__",
		".next", ".cache", ".DS_Store", "*.tmp", "*.swp", "*~",
	}
}

func isFSIgnoreRuleFile(name string) bool {
	return name == ".gitignore" || name == ".ragflowignore"
}

type fsIgnoreRule struct {
	base     string // relative directory of the ignore file ("" for root/config)
	segments []string
	negated  bool
	dirOnly  bool
	anchored bool
}

// FilesystemIgnore is a compiled ignore matcher shared by a filesystem
// source's scanner and watcher. Directory ignore files are cached per directory
// and invalidated on any .gitignore/.ragflowignore event, so matching is
// order-independent (works both for WalkDir order and random fsnotify events).
type FilesystemIgnore struct {
	root             string
	configured       []fsIgnoreRule
	respectGitignore bool
	allowHidden      bool

	mu       sync.Mutex
	dirRules map[string][]fsIgnoreRule // key: directory rel ("" for root)
}

// CompileFilesystemIgnore builds a matcher for one source.
func CompileFilesystemIgnore(ignore []string, respectGitignore, allowHidden bool, root string) *FilesystemIgnore {
	var configured []fsIgnoreRule
	configured = append(configured, parseFSIgnoreLines(strings.Join(ignore, "\n"), "")...)
	return &FilesystemIgnore{
		root:             root,
		configured:       configured,
		respectGitignore: respectGitignore,
		allowHidden:      allowHidden,
		dirRules:         map[string][]fsIgnoreRule{},
	}
}

// InvalidateAll drops cached directory .gitignore/.ragflowignore rules.
func (m *FilesystemIgnore) InvalidateAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.dirRules = map[string][]fsIgnoreRule{}
	m.mu.Unlock()
}

// Ignored reports whether a path (slash-separated relative path) should be
// excluded, with `hidden` reporting whether the dotfile rule caused it.
func (m *FilesystemIgnore) Ignored(rel, name string, isDir bool) (ignored bool, hidden bool) {
	if rel == "" || rel == "." {
		return false, false
	}
	if !m.allowHidden && strings.HasPrefix(name, ".") {
		return true, true
	}
	if isFSIgnoreRuleFile(name) {
		// Rule files configure indexing; they are not documents themselves.
		return true, false
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	rules := m.configured
	// Ancestor directories from root down to the entry's own parent directory
	// supply gitignore rules (root -> outer -> inner).
	ancestors := []string{""}
	if idx := strings.LastIndexByte(rel, '/'); idx >= 0 {
		prefix := rel[:idx]
		parts := strings.Split(prefix, "/")
		for i := range parts {
			ancestors = append(ancestors, strings.Join(parts[:i+1], "/"))
		}
	}
	var gitRules, ragflowRules []fsIgnoreRule
	if m.respectGitignore {
		for _, dirRel := range ancestors {
			dr, rr := m.dirRulesForLocked(dirRel)
			gitRules = append(gitRules, dr...)
			ragflowRules = append(ragflowRules, rr...)
		}
	}
	for _, group := range [][]fsIgnoreRule{rules, gitRules, ragflowRules} {
		for _, r := range group {
			if r.matches(rel, isDir) {
				ignored = !r.negated
			}
		}
	}
	return ignored, false
}

// dirRulesForLocked reads and caches .gitignore and .ragflowignore in one dir.
// Callers must hold m.mu.
func (m *FilesystemIgnore) dirRulesForLocked(dirRel string) ([]fsIgnoreRule, []fsIgnoreRule) {
	key := "g:" + dirRel
	cached, ok := m.dirRules[key]
	if ok {
		rf, _ := m.dirRules["r:"+dirRel]
		return cached, rf
	}
	var git, rf []fsIgnoreRule
	dirPath := m.root
	if dirRel != "" {
		dirPath = filepath.Join(m.root, filepath.FromSlash(dirRel))
	}
	if data, err := os.ReadFile(filepath.Join(dirPath, ".gitignore")); err == nil {
		git = parseFSIgnoreLines(string(data), dirRel)
	}
	if data, err := os.ReadFile(filepath.Join(dirPath, ".ragflowignore")); err == nil {
		rf = parseFSIgnoreLines(string(data), dirRel)
	}
	m.dirRules[key] = git
	m.dirRules["r:"+dirRel] = rf
	return git, rf
}

// FilesystemIgnoreRel is a pure pattern-list check (no directory file reads),
// used for simple pattern lists and compatibility helpers.
func FilesystemIgnoreRel(ignore []string, rel, name string, isDir bool) bool {
	rules := parseFSIgnoreLines(strings.Join(ignore, "\n"), "")
	ignored := false
	for _, r := range rules {
		if r.matches(rel, isDir) {
			ignored = !r.negated
		}
	}
	return ignored
}

func parseFSIgnoreLines(content, base string) []fsIgnoreRule {
	var rules []fsIgnoreRule
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		// Trim trailing unescaped spaces per gitignore syntax.
		for strings.HasSuffix(line, " ") && !strings.HasSuffix(line, "\\ ") {
			line = line[:len(line)-1]
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		rule := fsIgnoreRule{base: path.Clean(base)}
		if rule.base == "." {
			rule.base = ""
		}
		if strings.HasPrefix(line, `\#`) {
			line = line[1:]
		}
		if strings.HasPrefix(line, "!") {
			rule.negated = true
			line = line[1:]
		} else if strings.HasPrefix(line, `\!`) {
			line = line[1:]
		}
		if strings.HasSuffix(line, "/") {
			rule.dirOnly = true
			line = strings.TrimRight(line, "/")
		}
		line = strings.TrimPrefix(line, "/")
		if strings.Contains(line, "/") {
			rule.anchored = true
		}
		if line == "" {
			continue
		}
		for _, seg := range strings.Split(line, "/") {
			if seg != "" {
				// Unescape spaces and other simple backslash escapes for path.Match.
				rule.segments = append(rule.segments, unescapeIgnoreSegment(seg))
			}
		}
		if len(rule.segments) > 0 {
			rules = append(rules, rule)
		}
	}
	return rules
}

func unescapeIgnoreSegment(seg string) string {
	seg = strings.ReplaceAll(seg, `\ `, " ")
	seg = strings.ReplaceAll(seg, `\#`, "#")
	seg = strings.ReplaceAll(seg, `\!`, "!")
	seg = strings.ReplaceAll(seg, `\\`, `\`)
	return seg
}

func (r fsIgnoreRule) matches(rel string, isDir bool) bool {
	if r.dirOnly && !isDir {
		return false
	}
	relBase := rel
	if r.base != "" {
		if !strings.HasPrefix(rel, r.base+"/") {
			return false
		}
		relBase = strings.TrimPrefix(rel, r.base+"/")
	}
	if relBase == "" || relBase == "." {
		return false
	}
	segs := strings.Split(relBase, "/")
	if r.anchored {
		return matchFSIgnoreSegments(r.segments, segs)
	}
	for i := 0; i < len(segs); i++ {
		if matchFSIgnoreSegments(r.segments, segs[i:]) {
			return true
		}
	}
	return false
}

func matchFSIgnoreSegments(pats, segs []string) bool {
	if len(pats) == 0 {
		return len(segs) == 0
	}
	if pats[0] == "**" {
		if len(pats) == 1 {
			return len(segs) > 0
		}
		for k := 0; k <= len(segs); k++ {
			if matchFSIgnoreSegments(pats[1:], segs[k:]) {
				return true
			}
		}
		return false
	}
	if len(segs) == 0 {
		return false
	}
	ok, err := path.Match(pats[0], segs[0])
	if err != nil {
		ok = pats[0] == segs[0]
	}
	return ok && matchFSIgnoreSegments(pats[1:], segs[1:])
}

// filesystemPathIgnored keeps the original helper signature working with the
// gitignore-style matcher.
func filesystemPathIgnored(ignore []string, rel, name string) bool {
	return FilesystemIgnoreRel(ignore, rel, name, false)
}
