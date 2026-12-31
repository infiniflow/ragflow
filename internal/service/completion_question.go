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

package service

import "errors"

// ResolveStoreHistoryMessages defaults to storage; only an explicit false is supported.
func ResolveStoreHistoryMessages(kwargs map[string]interface{}) (bool, error) {
	value, exists := kwargs["store_history_messages"]
	if !exists {
		return true, nil
	}
	if store, ok := value.(bool); !ok || store {
		return false, errors.New("`store_history_messages` only supports false.")
	}
	return false, nil
}

// CompletionMessages returns the messages a completion runs on. An explicit
// question/query collapses the request to that single user turn; otherwise the
// caller's own history is kept untouched.
func CompletionMessages(question, query string, messages []map[string]interface{}) []map[string]interface{} {
	text := question
	if text == "" {
		text = query
	}
	if text == "" {
		return messages
	}
	return []map[string]interface{}{{"role": "user", "content": text}}
}

// ResolveCompletionQuestion picks explicit question/query text before the final user message.
func ResolveCompletionQuestion(question, query string, messages []map[string]interface{}) (string, error) {
	if question != "" {
		return question, nil
	}
	if query != "" {
		return query, nil
	}
	if len(messages) == 0 {
		return "", nil
	}
	message := messages[len(messages)-1]
	if message["role"] != "user" {
		return "", errors.New("The last content of this conversation is not from user.")
	}
	return NormalizeOpenAIMessageContent(message["content"])
}
