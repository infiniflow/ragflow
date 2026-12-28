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
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"ragflow/internal/dao/localsource"
)

const (
	previewMaxVisitedFiles = 150000
	previewMaxDuration     = 10 * time.Second
)

type FilesystemFormatStat struct {
	Ext   string `json:"ext"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
}

type FilesystemDirStat struct {
	Path  string `json:"path"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
}

// FilesystemPreview is the dry-run folder summary shown before a local source
// is created or confirmed.
type FilesystemPreview struct {
	Root            string                 `json:"root"`
	Recursive       bool                   `json:"recursive"`
	FileCount       int                    `json:"file_count"`
	TotalBytes      int64                  `json:"total_bytes"`
	FormatBreakdown []FilesystemFormatStat `json:"format_breakdown"`
	SkippedByReason map[string]int         `json:"skipped_by_reason"`
	IgnoredFiles    int                    `json:"ignored_files"`
	HiddenFiles     int                    `json:"hidden_files"`
	TopDirectories  []FilesystemDirStat    `json:"top_directories"`
	Truncated       bool                   `json:"truncated"`
	Warnings        []string               `json:"warnings"`
	Ignore          []string               `json:"ignore"`
}

var errPreviewStopWalk = errors.New("preview budget reached")

// PreviewScan walks the folder with the exact same ignore rules, dataless
// detection and admission classification as a real scan, without hashing or
// indexing anything. It reports format distribution, skip reasons and the
// heaviest top-level subdirectories so users can narrow scope before paying
// the parse + embedding cost.
func (c *FilesystemConnector) PreviewScan(ctx context.Context) (FilesystemPreview, error) {
	out := FilesystemPreview{
		Root:            c.root,
		Recursive:       c.recursive,
		SkippedByReason: map[string]int{},
		Ignore:          c.ignore,
		Warnings:        []string{},
	}
	if err := c.checkVolume(); err != nil {
		return out, err
	}
	walkCtx, cancel := context.WithTimeout(ctx, previewMaxDuration)
	defer cancel()

	type bucket struct {
		files int
		bytes int64
	}
	formats := map[string]*bucket{}
	dirs := map[string]*bucket{}
	var visited int

	err := filepath.WalkDir(c.root, func(absolute string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if walkCtx.Err() != nil || visited >= previewMaxVisitedFiles {
			out.Truncated = true
			return errPreviewStopWalk
		}
		if absolute == c.root {
			return nil
		}
		rel, err := filepath.Rel(c.root, absolute)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if !c.recursive && entry.IsDir() {
			// Keep root-level files in non-recursive previews, matching scan.
			return fs.SkipDir
		}
		if isInternalDataDirRel(c.root, relSlash) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if ignored, hidden := c.ignoreMatcher.Ignored(relSlash, entry.Name(), entry.IsDir()); ignored {
			if entry.IsDir() {
				// Pruned subtrees are never descended into or statted file by file.
				return fs.SkipDir
			}
			if hidden {
				out.HiddenFiles++
			} else {
				out.IgnoredFiles++
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 || entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		visited++

		if filesystemIsDataless(info) {
			out.SkippedByReason[localsource.ReasonCloudPlaceholder]++
			return nil
		}
		e := filesystemEntry{rel: relSlash, size: info.Size()}
		c.classifyFilesystemAdmission(relSlash, &e)
		if e.skipCode != "" {
			out.SkippedByReason[e.skipCode]++
			return nil
		}

		name := path.Base(relSlash)
		ext := strings.ToLower(path.Ext(name))
		if ext == "" || ext == "." {
			ext = "(no ext)"
		}
		out.FileCount++
		out.TotalBytes += e.size
		fb := formats[ext]
		if fb == nil {
			fb = &bucket{}
			formats[ext] = fb
		}
		fb.files++
		fb.bytes += e.size

		topDir := "(root)"
		if idx := strings.IndexByte(relSlash, '/'); idx > 0 {
			topDir = relSlash[:idx]
		}
		db := dirs[topDir]
		if db == nil {
			db = &bucket{}
			dirs[topDir] = db
		}
		db.files++
		db.bytes += e.size
		return nil
	})
	if err != nil && !errors.Is(err, errPreviewStopWalk) && !errors.Is(err, context.DeadlineExceeded) {
		return out, err
	}
	if walkCtx.Err() != nil {
		out.Truncated = true
	}

	out.FormatBreakdown = make([]FilesystemFormatStat, 0, len(formats))
	for ext, b := range formats {
		out.FormatBreakdown = append(out.FormatBreakdown, FilesystemFormatStat{Ext: ext, Files: b.files, Bytes: b.bytes})
	}
	sort.Slice(out.FormatBreakdown, func(i, j int) bool {
		if out.FormatBreakdown[i].Files != out.FormatBreakdown[j].Files {
			return out.FormatBreakdown[i].Files > out.FormatBreakdown[j].Files
		}
		return out.FormatBreakdown[i].Ext < out.FormatBreakdown[j].Ext
	})
	if len(out.FormatBreakdown) > 12 {
		var restFiles int
		var restBytes int64
		for _, extra := range out.FormatBreakdown[12:] {
			restFiles += extra.Files
			restBytes += extra.Bytes
		}
		out.FormatBreakdown = append(out.FormatBreakdown[:12], FilesystemFormatStat{Ext: "other", Files: restFiles, Bytes: restBytes})
	}

	out.TopDirectories = make([]FilesystemDirStat, 0, len(dirs))
	for d, b := range dirs {
		out.TopDirectories = append(out.TopDirectories, FilesystemDirStat{Path: d, Files: b.files, Bytes: b.bytes})
	}
	sort.Slice(out.TopDirectories, func(i, j int) bool {
		if out.TopDirectories[i].Bytes != out.TopDirectories[j].Bytes {
			return out.TopDirectories[i].Bytes > out.TopDirectories[j].Bytes
		}
		return out.TopDirectories[i].Path < out.TopDirectories[j].Path
	})
	if len(out.TopDirectories) > 6 {
		out.TopDirectories = out.TopDirectories[:6]
	}

	if out.FileCount > 50000 || out.TotalBytes > 5<<30 {
		out.Warnings = append(out.Warnings, "This folder is large; first indexing and embedding may take a long time. Consider adding ignore rules for subdirectories you do not need.")
	}
	if out.Truncated {
		out.Warnings = append(out.Warnings, "Preview stopped early on a very large or slow tree; counts are a lower bound.")
	}
	if n := out.SkippedByReason[localsource.ReasonCloudPlaceholder]; n > 0 {
		out.Warnings = append(out.Warnings, "Cloud placeholder files (e.g. iCloud or OneDrive on-demand files) are skipped so indexing never triggers mass downloads. Download them locally first to index them.")
	}
	if n := out.SkippedByReason[localsource.ReasonVideo]; n > 0 {
		out.Warnings = append(out.Warnings, "Video files have no parser and are excluded before indexing.")
	}
	return out, nil
}
