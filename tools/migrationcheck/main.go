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

package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path"
	"regexp"
	"sort"
	"strings"
)

const migrationDir = "internal/migration/"

var versionName = regexp.MustCompile(`^v([0-9]{6})_[a-z0-9_]+\.go$`)

func git(args ...string) []string {
	output, err := exec.Command("git", args...).Output()
	if err != nil {
		fmt.Fprintf(os.Stderr, "git %v: %v\n", args, err)
		os.Exit(1)
	}
	return strings.Split(strings.TrimSuffix(string(output), "\x00"), "\x00")
}

func isVersionFile(file string) bool {
	name := path.Base(file)
	return path.Dir(file)+"/" == migrationDir && !strings.HasSuffix(name, "_test.go") && len(name) > 1 &&
		name[0] == 'v' && name[1] >= '0' && name[1] <= '9'
}

func main() {
	baseFiles := make(map[string]bool)
	var changedFiles []string
	var baseMax string
	if len(os.Args) == 2 {
		changedFiles = git("diff", "--name-only", "-z", os.Args[1], "--", migrationDir)
		for _, file := range git("ls-tree", "-rz", "--name-only", os.Args[1], "--", migrationDir) {
			if match := versionName.FindStringSubmatch(path.Base(file)); isVersionFile(file) && match != nil {
				baseFiles[file] = true
				baseMax = max(baseMax, match[1])
			}
		}
	}
	// Only exact renames of colliding IDs may repair an already-invalid history.
	repaired := make(map[string]bool)
	baseNames := make(map[string]map[string]bool)
	for file := range baseFiles {
		version := versionName.FindStringSubmatch(path.Base(file))[1]
		if baseNames[version] == nil {
			baseNames[version] = make(map[string]bool)
		}
		name := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(path.Base(file), ".go"), "_ee_stub"), "_ee")
		baseNames[version][name] = true
	}
	if len(os.Args) == 2 {
		renames, renameErr := exec.Command("git", "diff", "--name-status", "--find-renames=100%", os.Args[1], "--", migrationDir).Output()
		if renameErr != nil {
			fmt.Fprintln(os.Stderr, renameErr)
			os.Exit(1)
		}
		for _, line := range strings.Split(string(renames), "\n") {
			fields := strings.Fields(line)
			if len(fields) != 3 || fields[0] != "R100" || !baseFiles[fields[1]] {
				continue
			}
			version := versionName.FindStringSubmatch(path.Base(fields[1]))[1]
			if len(baseNames[version]) < 2 {
				continue
			}
			before, err := exec.Command("git", "show", os.Args[1]+":"+fields[1]).Output()
			after, readErr := os.ReadFile(fields[2])
			if err == nil && readErr == nil && bytes.Equal(before, after) {
				repaired[fields[1]] = true
			}
		}
	}
	// Retire only the exact OSS no-op registrations mistakenly shipped in #23757.
	// Their recorded IDs remain untouched; EE table creation uses a fresh ID.
	for file, blob := range map[string]string{
		migrationDir + "v000021_dataset_availability.go": "b8daa962a740bd7699a6c8141b26c5da5526a9e4",
		migrationDir + "v000022_dataset_user_expiry.go":  "7918afd99658def4554efad79192a631aafe6863",
	} {
		if _, err := os.Stat(file); os.IsNotExist(err) && baseFiles[file] {
			output, err := exec.Command("git", "rev-parse", os.Args[1]+":"+file).Output()
			if err == nil && strings.TrimSpace(string(output)) == blob {
				repaired[file] = true
			}
		}
	}
	failed := false
	fail := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
		failed = true
	}
	for _, file := range changedFiles {
		// A migration's test file is not history: no database ever applies it.
		// Adding a migration raises the version the runner records, and an
		// assertion that pinned the old number has to move with it. The version
		// checks below skip _test.go for the same reason.
		if baseFiles[file] && !repaired[file] && !strings.HasSuffix(file, "_test.go") {
			fail("%s: add a new migration version to change a published migration", file)
		}
	}
	versions := make(map[string][]string)
	visited := make(map[string]bool)
	for _, file := range git("ls-files", "-z", "--cached", "--others", "--exclude-standard") {
		if visited[file] || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			continue
		}
		visited[file] = true
		if _, err := os.Stat(file); os.IsNotExist(err) {
			continue
		}

		fset := token.NewFileSet()
		source, err := parser.ParseFile(fset, file, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			fail("%v", err)
			continue
		}
		autoMigrateCalls := 0
		daoImports := make(map[string]bool)
		for _, spec := range source.Imports {
			if spec.Path.Value == `"ragflow/internal/dao"` {
				name := "dao"
				if spec.Name != nil {
					name = spec.Name.Name
				}
				daoImports[name] = true
			}
		}
		ast.Inspect(source, func(node ast.Node) bool {
			switch expr := node.(type) {
			case *ast.Ident:
				if daoImports["."] && expr.Name == "MigrateLegacy" && file != migrationDir+"legacy.go" {
					fail("%s: historical migrations must run through the migration runner", fset.Position(expr.Pos()))
				}
			case *ast.SelectorExpr:
				if expr.Sel.Name == "AutoMigrate" {
					autoMigrateCalls++
				}
				if name, ok := expr.X.(*ast.Ident); ok && daoImports[name.Name] && expr.Sel.Name == "MigrateLegacy" && file != migrationDir+"legacy.go" {
					fail("%s: historical migrations must run through the migration runner", fset.Position(expr.Pos()))
				}
			}
			return true
		})
		allow := 0
		switch file {
		case "internal/dao/database.go", "internal/dao/conversation_history_migration.go":
			allow = 1
		}
		if autoMigrateCalls > allow {
			fail("%s: AutoMigrate is reserved for the historical metadata baseline", file)
		}
		if !isVersionFile(file) {
			continue
		}
		match := versionName.FindStringSubmatch(path.Base(file))
		if match == nil || match[1] == "000000" || !registersMigration(source) {
			fail("%s: expected vNNNNNN_description.go with a positive version and one registration in init", file)
			continue
		}
		var expectedTag string
		switch {
		case strings.HasSuffix(file, "_ee_stub.go"):
			expectedTag = "//go:build !ee"
		case strings.HasSuffix(file, "_ee.go"):
			expectedTag = "//go:build ee"
		}
		var buildTag string
		for _, group := range source.Comments {
			for _, comment := range group.List {
				if strings.HasPrefix(comment.Text, "//go:build ") {
					buildTag = comment.Text
				}
			}
		}
		if buildTag != expectedTag {
			fail("%s: expected build constraint %q, found %q", file, expectedTag, buildTag)
		}
		version := match[1]
		versions[version] = append(versions[version], file)
		// Complete an existing latest-version pair in either synchronization order.
		completesBasePair := version == baseMax && expectedTag == "//go:build ee" &&
			baseFiles[strings.TrimSuffix(file, "_ee.go")+"_ee_stub.go"] ||
			version == baseMax && expectedTag == "//go:build !ee" &&
				baseFiles[strings.TrimSuffix(file, "_ee_stub.go")+"_ee.go"]
		if !baseFiles[file] && version <= baseMax && !completesBasePair {
			fail("%s: new migration version must be greater than %s", file, baseMax)
		}
	}
	for file := range baseFiles {
		if _, err := os.Stat(file); os.IsNotExist(err) && !repaired[file] {
			fail("%s: published migration files must remain in the history", file)
		}
	}
	for version, files := range versions {
		sort.Strings(files)
		if len(files) == 1 {
			if strings.HasSuffix(files[0], "_ee.go") {
				fail("%s: enterprise migrations require a matching _ee_stub.go file", files[0])
			}
			continue
		}
		if len(files) == 2 && strings.HasSuffix(files[0], "_ee.go") &&
			strings.TrimSuffix(files[0], "_ee.go")+"_ee_stub.go" == files[1] {
			continue
		}
		fail("migration %s has duplicate files: %v", version, files)
	}
	if failed {
		os.Exit(1)
	}
}

func registersMigration(source *ast.File) bool {
	count := 0
	for _, decl := range source.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name != "init" || fn.Body == nil {
			continue
		}
		for _, stmt := range fn.Body.List {
			expr, ok := stmt.(*ast.ExprStmt)
			if !ok {
				continue
			}
			call, ok := expr.X.(*ast.CallExpr)
			if !ok {
				continue
			}
			if name, ok := call.Fun.(*ast.Ident); ok && name.Name == "register" {
				count++
			}
		}
	}
	return count == 1
}
