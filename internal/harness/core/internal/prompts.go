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

// Package internal provides shared internal helpers for core.
package internal

// Language represents the language for agent prompts.
type Language string

const (
	LanguageEnglish Language = "en"
	LanguageChinese Language = "zh"
)

var currentLanguage Language = LanguageEnglish

func SetLanguage(lang Language) { currentLanguage = lang }
func GetLanguage() Language     { return currentLanguage }

func GetPrompt(en, zh string) string {
	if currentLanguage == LanguageChinese {
		return zh
	}
	return en
}

var (
	DefaultSystemPrompt = GetPrompt(
		"You are a helpful assistant. Use available tools to accomplish tasks.",
		"你是一个有用的助手。使用可用工具完成任务。",
	)
	TransferPrompt = GetPrompt(
		"You can transfer to the following agents: ",
		"你可以转移到以下助手：",
	)
	ExitPrompt = GetPrompt(
		"Say 'FINISH' when the task is complete.",
		"完成任务后请说'完成'。",
	)
)
