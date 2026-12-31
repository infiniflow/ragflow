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
	"context"
	"fmt"

	"ragflow/internal/common"
)

// unsupportedMethods provides the optional ModelDriver methods for a driver
// whose provider does not offer them: each one returns a "no such method"
// error. A driver embeds it and defines the methods its provider supports.
type unsupportedMethods struct {
	providerName string
}

func (u unsupportedMethods) noSuchMethod(method string) error {
	return fmt.Errorf("%s: no such method: %s", u.providerName, method)
}

func (u unsupportedMethods) Balance(context.Context, *APIConfig) (map[string]interface{}, error) {
	return nil, u.noSuchMethod("Balance")
}

func (u unsupportedMethods) Rerank(context.Context, *string, RerankRequest, *APIConfig, *RerankConfig, *common.ModelUsage) (*RerankResponse, error) {
	return nil, u.noSuchMethod("Rerank")
}

func (u unsupportedMethods) TranscribeAudio(context.Context, *string, *string, *APIConfig, *ASRConfig, *common.ModelUsage) (*ASRResponse, error) {
	return nil, u.noSuchMethod("TranscribeAudio")
}

func (u unsupportedMethods) TranscribeAudioWithSender(context.Context, *string, *string, *APIConfig, *ASRConfig, *common.ModelUsage, func(*string, *string) error) error {
	return u.noSuchMethod("TranscribeAudioWithSender")
}

func (u unsupportedMethods) AudioSpeech(context.Context, *string, *string, *APIConfig, *TTSConfig, *common.ModelUsage) (*TTSResponse, error) {
	return nil, u.noSuchMethod("AudioSpeech")
}

func (u unsupportedMethods) AudioSpeechWithSender(context.Context, *string, *string, *APIConfig, *TTSConfig, *common.ModelUsage, func(*string, *string) error) error {
	return u.noSuchMethod("AudioSpeechWithSender")
}

func (u unsupportedMethods) OCRFile(context.Context, *string, []byte, *string, *APIConfig, *OCRConfig, *common.ModelUsage) (*OCRFileResponse, error) {
	return nil, u.noSuchMethod("OCRFile")
}

func (u unsupportedMethods) ParseFile(context.Context, *string, []byte, *string, *APIConfig, *ParseFileConfig, *common.ModelUsage) (*ParseFileResponse, error) {
	return nil, u.noSuchMethod("ParseFile")
}

func (u unsupportedMethods) ListTasks(context.Context, *APIConfig) ([]ListTaskStatus, error) {
	return nil, u.noSuchMethod("ListTasks")
}

func (u unsupportedMethods) ShowTask(context.Context, string, *APIConfig) (*TaskResponse, error) {
	return nil, u.noSuchMethod("ShowTask")
}

func (u unsupportedMethods) Decide(context.Context, *string, *DecideRequest, *APIConfig, *common.ModelUsage) (*DecideResponse, error) {
	return nil, u.noSuchMethod("Decide")
}
