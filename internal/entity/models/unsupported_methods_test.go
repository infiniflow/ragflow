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

package models

import (
	"strings"
	"testing"
)

func TestUnsupportedMethodsNameProviderAndMethod(t *testing.T) {
	ctx := t.Context()
	var driver ModelDriver = NewVertexAIModel(nil, URLSuffix{})
	errs := map[string]error{}
	_, errs["Balance"] = driver.Balance(ctx, nil)
	_, errs["Rerank"] = driver.Rerank(ctx, nil, RerankRequest{}, nil, nil, nil)
	_, errs["TranscribeAudio"] = driver.TranscribeAudio(ctx, nil, nil, nil, nil, nil)
	errs["TranscribeAudioWithSender"] = driver.TranscribeAudioWithSender(ctx, nil, nil, nil, nil, nil, nil)
	_, errs["AudioSpeech"] = driver.AudioSpeech(ctx, nil, nil, nil, nil, nil)
	errs["AudioSpeechWithSender"] = driver.AudioSpeechWithSender(ctx, nil, nil, nil, nil, nil, nil)
	_, errs["OCRFile"] = driver.OCRFile(ctx, nil, nil, nil, nil, nil, nil)
	_, errs["ParseFile"] = driver.ParseFile(ctx, nil, nil, nil, nil, nil, nil)
	_, errs["ListTasks"] = driver.ListTasks(ctx, nil)
	_, errs["ShowTask"] = driver.ShowTask(ctx, "", nil)
	_, errs["Decide"] = driver.Decide(ctx, nil, nil, nil, nil)
	for method, err := range errs {
		if err == nil || !strings.HasSuffix(err.Error(), "Google Cloud: no such method: "+method) {
			t.Errorf("%s error = %v", method, err)
		}
	}
}
