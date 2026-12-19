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

package nats

import (
	"context"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// subjectOnlyMsg is the minimal jetstream.Msg stub needed to verify that
// NatsMessageHandle reports the subject the message actually arrived on.
type subjectOnlyMsg struct {
	subject string
}

func (m *subjectOnlyMsg) Metadata() (*jetstream.MsgMetadata, error) { return nil, nil }
func (m *subjectOnlyMsg) Data() []byte                              { return nil }
func (m *subjectOnlyMsg) Headers() nats.Header                      { return nil }
func (m *subjectOnlyMsg) Subject() string                           { return m.subject }
func (m *subjectOnlyMsg) Reply() string                             { return "" }
func (m *subjectOnlyMsg) Ack() error                                { return nil }
func (m *subjectOnlyMsg) DoubleAck(context.Context) error           { return nil }
func (m *subjectOnlyMsg) Nak() error                                { return nil }
func (m *subjectOnlyMsg) NakWithDelay(time.Duration) error          { return nil }
func (m *subjectOnlyMsg) InProgress() error                         { return nil }
func (m *subjectOnlyMsg) Term() error                               { return nil }
func (m *subjectOnlyMsg) TermWithReason(string) error               { return nil }

func TestNatsMessageHandleSubject(t *testing.T) {
	const want = "high.tasks.RAGFLOW"
	handle := NewNatsMessageHandle(&subjectOnlyMsg{subject: want}, 0)
	if got := handle.Subject(); got != want {
		t.Errorf("NatsMessageHandle.Subject() = %q, want %q", got, want)
	}
}
