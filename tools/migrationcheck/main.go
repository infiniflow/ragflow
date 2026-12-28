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

func gitOutput(args ...string) []byte {
	output, err := exec.Command("git", args...).Output()
	if err != nil {
		fmt.Fprintf(os.Stderr, "git %v: %v\n", args, err)
		os.Exit(1)
	}
	return output
}

func git(args ...string) []string {
	return strings.Split(strings.TrimSuffix(string(gitOutput(args...)), "\x00"), "\x00")
}

func isMigrationSource(file string) bool {
	return path.Dir(file)+"/" == migrationDir && strings.HasSuffix(file, ".go") && !strings.HasSuffix(file, "_test.go")
}

func isVersionFile(file string) bool {
	name := path.Base(file)
	return isMigrationSource(file) && len(name) > 1 &&
		name[0] == 'v' && name[1] >= '0' && name[1] <= '9'
}

func main() {
	var base string
	if len(os.Args) == 2 {
		base = os.Args[1]
	}
	if !checkMigrations(base) {
		os.Exit(1)
	}
}

func checkMigrations(base string) bool {
	failed := false
	fail := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
		failed = true
	}
	baseFiles := make(map[string]bool)
	var baseMax string
	if base != "" {
		for _, file := range git("ls-tree", "-rz", "--name-only", base, "--", migrationDir) {
			if !isMigrationSource(file) {
				continue
			}
			source, err := parser.ParseFile(token.NewFileSet(), file, gitOutput("show", base+":"+file), parser.SkipObjectResolution)
			if err != nil {
				fail("%s:%s: %v", base, file, err)
				continue
			}
			if total, _ := countMigrationRegistrations(source); total == 0 {
				continue
			}
			baseFiles[file] = true
			if match := versionName.FindStringSubmatch(path.Base(file)); match != nil {
				baseMax = max(baseMax, match[1])
			}
		}
		for _, file := range git("diff", "--name-only", "--no-renames", "-z", base, "--", migrationDir) {
			if baseFiles[file] {
				fail("%s: add a new migration version to change a published migration", file)
			}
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
		if !isMigrationSource(file) {
			continue
		}
		total, inInit := countMigrationRegistrations(source)
		if total == 0 && !isVersionFile(file) {
			continue
		}
		match := versionName.FindStringSubmatch(path.Base(file))
		if match == nil || match[1] == "000000" || total != 1 || inInit != 1 {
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
	return !failed
}

func countMigrationRegistrations(source *ast.File) (total, inInit int) {
	ast.Inspect(source, func(node ast.Node) bool {
		if isRegistrationCall(node) {
			total++
		}
		return true
	})
	for _, decl := range source.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name != "init" || fn.Body == nil {
			continue
		}
		for _, stmt := range fn.Body.List {
			if expr, ok := stmt.(*ast.ExprStmt); ok && isRegistrationCall(expr.X) {
				inInit++
			}
		}
	}
	return total, inInit
}

func isRegistrationCall(node ast.Node) bool {
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return false
	}
	name, ok := call.Fun.(*ast.Ident)
	return ok && name.Name == "register"
}
