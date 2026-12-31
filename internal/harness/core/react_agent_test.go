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

package core

import (
	"testing"

	"ragflow/internal/harness/core/schema"
)

func TestBuildModelInputFromState_PrependsSystemForBothVariants(t *testing.T) {
	t.Run("agentic", func(t *testing.T) {
		msgs := []*schema.AgenticMessage{schema.UserAgenticMessage("hi")}
		out := buildModelInputFromState(msgs, "sys")
		if len(out) != 2 {
			t.Fatalf("want 2 msgs (system+user), got %d", len(out))
		}
		if out[0].Role != schema.AgenticRoleSystem || out[0].Content != "sys" {
			t.Fatalf("system msg wrong: %+v", out[0])
		}
		if len(out[0].ContentBlocks) != 1 || out[0].ContentBlocks[0].Text != "sys" {
			t.Fatalf("system content blocks wrong: %+v", out[0].ContentBlocks)
		}
		if out[1].Content != "hi" {
			t.Fatalf("user msg lost: %+v", out[1])
		}
	})
	t.Run("message", func(t *testing.T) {
		msgs := []*schema.Message{schema.UserMessage("hi")}
		out := buildModelInputFromState(msgs, "sys")
		if len(out) != 2 || out[0].Role != schema.RoleSystem || out[0].Content != "sys" {
			t.Fatalf("bad system msg: %+v", out)
		}
		if out[1].Content != "hi" {
			t.Fatalf("user msg lost: %+v", out[1])
		}
	})
	t.Run("no-instruction", func(t *testing.T) {
		msgs := []*schema.AgenticMessage{schema.UserAgenticMessage("hi")}
		if out := buildModelInputFromState(msgs, ""); len(out) != 1 {
			t.Fatalf("want 1 msg, got %d", len(out))
		}
	})
}

func TestSystemAgenticMessage_Shape(t *testing.T) {
	m := schema.SystemAgenticMessage("hello")
	if m.Role != schema.AgenticRoleSystem || m.Content != "hello" {
		t.Fatalf("bad: %+v", m)
	}
	if len(m.ContentBlocks) != 1 || m.ContentBlocks[0].Type != "text" || m.ContentBlocks[0].Text != "hello" {
		t.Fatalf("bad blocks: %+v", m.ContentBlocks)
	}
}
