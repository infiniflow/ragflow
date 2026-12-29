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

//go:build !ee

package handler

import "github.com/gin-gonic/gin"

func readableArtifactSources(_ *gin.Context, _ string, groups [][]string) ([]bool, error) {
	visible := make([]bool, len(groups))
	for i := range visible {
		visible[i] = true
	}
	return visible, nil
}

func (h *DatasetArtifactHandler) artifactWriteAllowed(*gin.Context, string, []string) bool {
	return true
}
func (h *DatasetArtifactHandler) checkArtifactWrite(*gin.Context, string, []string) bool { return true }
func checkDatasetArtifactWrite(*gin.Context, string) bool                                { return true }
func checkDocumentGraphWrite(*gin.Context, string) error                                 { return nil }
func wikiPageSourceReadable(*gin.Context, string, string, string) bool                   { return true }
