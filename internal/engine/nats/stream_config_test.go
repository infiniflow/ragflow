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
	"encoding/json"
	"errors"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	"ragflow/internal/common"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// newEmbeddedNatsServer starts an in-process JetStream-enabled NATS server on
// a random port and returns its host/port.
func newEmbeddedNatsServer(t *testing.T) (string, int) {
	t.Helper()
	storeDir := t.TempDir()
	opts := &server.Options{
		Port:      -1,
		JetStream: true,
		StoreDir:  storeDir,
		NoLog:     true,
		NoSigs:    true,
	}
	ns, err := server.NewServer(opts)
	if err != nil {
		t.Fatalf("create embedded NATS server: %v", err)
	}
	ns.Start()
	if !ns.ReadyForConnections(10 * time.Second) {
		ns.Shutdown()
		t.Fatal("embedded NATS server did not become ready")
	}
	t.Cleanup(func() {
		ns.Shutdown()
		ns.WaitForShutdown()
		// WaitForShutdown stops the server goroutines but a late JetStream
		// consumer/stream state file handle can still make testing.T's TempDir
		// RemoveAll fail with "directory not empty". Retry until the store dir
		// is removable so the framework cleanup becomes a no-op.
		deadline := time.Now().Add(5 * time.Second)
		for {
			if err := os.RemoveAll(storeDir); err == nil {
				break
			} else if time.Now().After(deadline) {
				t.Errorf("remove JetStream store dir %s: %v", storeDir, err)
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	addr := ns.Addr().(*net.TCPAddr)
	return "127.0.0.1", addr.Port
}

// TestPublishTaskDeliversRepeatedTaskIDs: publishing the same task_id twice
// MUST land two messages. Ingestion tasks reuse the task_id across publish
// attempts (the FAILED/STOPPED→CREATED retry path), and a JetStream MsgID
// dedup would suppress the retry republish within the Duplicates window even
// though the original message is long gone — stranding the task in CREATED
// with no message behind it ("already exists, status: CREATED" forever).
// This test is the regression guard against reintroducing publish dedup.
func TestPublishTaskDeliversRepeatedTaskIDs(t *testing.T) {
	host, port := newEmbeddedNatsServer(t)
	engine := NewNatsEngine(host, port)
	if err := engine.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := engine.InitConsumer(common.DefaultTierSubject()); err != nil {
		t.Fatalf("InitConsumer: %v", err)
	}

	payload, err := json.Marshal(common.TaskMessage{TaskID: "task-repeat-1", TaskType: common.TaskTypeIngestionTask})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err = engine.PublishTask(common.DefaultTierSubject(), payload); err != nil {
		t.Fatalf("first PublishTask: %v", err)
	}
	if err = engine.PublishTask(common.DefaultTierSubject(), payload); err != nil {
		t.Fatalf("repeated PublishTask: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	info, err := engine.stream.Info(ctx)
	if err != nil {
		t.Fatalf("stream info: %v", err)
	}
	if info.State.Msgs != 2 {
		t.Fatalf("stream holds %d messages after two publishes of the same task_id, want 2 (publish dedup strands retry republishes)", info.State.Msgs)
	}

	// A payload without a decodable TaskMessage shape must not fail either.
	if err = engine.PublishTask(common.DefaultTierSubject(), []byte("not-json")); err != nil {
		t.Fatalf("non-TaskMessage PublishTask: %v", err)
	}
}

// JetStream counts deliveries per stream message. Exhaust the old message's
// budget and publish a replacement with the same task ID before acknowledging it.
func TestIngestionRetryHasItsOwnDeliveryBudget(t *testing.T) {
	queue := newTaskQueue(t)
	defer queue.Close()
	publish := func(runID string) {
		t.Helper()
		payload, err := json.Marshal(common.TaskMessage{
			TaskID: "reused-task", TaskType: common.TaskTypeIngestionTask, RunID: runID,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := queue.PublishTask(common.DefaultTierSubject(), payload); err != nil {
			t.Fatal(err)
		}
	}
	next := func(runID string, attempt int) *NatsMessageHandle {
		t.Helper()
		msg, err := queue.consumer.Next(jetstream.FetchMaxWait(5 * time.Second))
		if err != nil {
			t.Fatal(err)
		}
		handle := NewNatsMessageHandle(msg)
		meta, err := msg.Metadata()
		if err != nil {
			t.Fatal(err)
		}
		if got := handle.GetMessage(); got.RunID != runID || meta.NumDelivered != uint64(attempt) {
			t.Fatalf("got %q delivery %d, want %q delivery %d", got.RunID, meta.NumDelivered, runID, attempt)
		}
		return handle
	}

	publish("first")
	limit := queue.consumer.CachedInfo().Config.MaxDeliver
	if limit < 2 {
		t.Fatalf("expected a bounded redelivery policy, got MaxDeliver=%d", limit)
	}
	for i := 1; i < limit; i++ {
		if err := next("first", i).Nack(); err != nil {
			t.Fatal(err)
		}
	}
	last := next("first", limit)
	publish("replacement")
	if err := last.Ack(); err != nil {
		t.Fatal(err)
	}
	if err := next("replacement", 1).Ack(); err != nil {
		t.Fatal(err)
	}
}

// TestInitMigratesLegacyStreamConfig: the primary tier stream created by an
// older deployment (1MB MaxBytes, server-default Duplicates) must be migrated
// in place by Init instead of being left stale behind an "already exists" error.
// The server-side config is the merge base: fields the wanted config does not
// own (Retention, Duplicates) must survive the update, and a stream whose
// subjects already match the wanted ones must keep them untouched. This guards
// the same migration contract as the pre-tiering single stream, now applied to
// the default lane. The lane-rename case is covered separately by
// TestInitMigratesStaleTierSubjects.
func TestInitMigratesLegacyStreamConfig(t *testing.T) {
	host, port := newEmbeddedNatsServer(t)

	nc, err := nats.Connect("nats://" + net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		t.Fatalf("connect legacy stream creator: %v", err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatalf("jetstream context: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	primary := tierStreams[defaultTier()]
	legacy, err := js.CreateStream(ctx, jetstream.StreamConfig{
		Name:      primary.streamName,
		Subjects:  primary.subjects,
		Retention: jetstream.WorkQueuePolicy,
		Storage:   jetstream.FileStorage,
		MaxMsgs:   1024 * 128,
		MaxBytes:  1024 * 1024,
	})
	if err != nil {
		t.Fatalf("create legacy stream: %v", err)
	}
	legacyInfo, err := legacy.Info(ctx)
	if err != nil {
		t.Fatalf("legacy stream info: %v", err)
	}
	// Precondition: the legacy stream differs from the wanted config (server
	// fills a 2m default Duplicates when unspecified, and Discard defaults to
	// DiscardOld).
	if legacyInfo.Config.MaxBytes != int64(1024*1024) {
		t.Fatalf("precondition: legacy MaxBytes = %d, want 1MB", legacyInfo.Config.MaxBytes)
	}
	if legacyInfo.Config.Discard != jetstream.DiscardOld {
		t.Fatalf("precondition: legacy Discard = %v, want DiscardOld", legacyInfo.Config.Discard)
	}

	engine := NewNatsEngine(host, port)
	if err := engine.Init(); err != nil {
		t.Fatalf("Init over legacy stream: %v", err)
	}

	info, err := engine.streams[defaultTier()].Info(ctx)
	if err != nil {
		t.Fatalf("stream info after migration: %v", err)
	}
	if got := info.Config.MaxBytes; got != int64(1024*1024*1024) {
		t.Fatalf("MaxBytes after migration = %d, want %d", got, int64(1024*1024*1024))
	}
	// Duplicates is deliberately NOT part of the wanted config (task publishes
	// carry no MsgID, so its dedup window never applies), which makes it a
	// non-owned field like Retention/Subjects: migration must leave the legacy
	// value exactly as it was.
	if got := info.Config.Duplicates; got != legacyInfo.Config.Duplicates {
		t.Fatalf("Duplicates after migration = %v, want the legacy %v (must not be reset)", got, legacyInfo.Config.Duplicates)
	}
	if got := info.Config.Discard; got != jetstream.DiscardNew {
		t.Fatalf("Discard after migration = %v, want DiscardNew", got)
	}
	// Non-owned fields must not be reset by the partial update.
	if got := info.Config.Retention; got != jetstream.WorkQueuePolicy {
		t.Fatalf("Retention after migration = %v, want WorkQueuePolicy (must not be reset)", got)
	}
	if !equalSubjects(info.Config.Subjects, primary.subjects) {
		t.Fatalf("Subjects after migration = %v, want %v", info.Config.Subjects, primary.subjects)
	}
}

// TestInitMigratesStaleTierSubjects: a stream left over from before a lane
// rename must have its subjects migrated by Init, otherwise publishes to the
// new subject fail with "nats: no response from stream" (JetStream 503 no
// responders: no stream matches the subject) and the failure repeats on every
// restart. Reproduces the tasks.RAGFLOW.medium -> medium.tasks.RAGFLOW rename.
func TestInitMigratesStaleTierSubjects(t *testing.T) {
	host, port := newEmbeddedNatsServer(t)

	nc, err := nats.Connect("nats://" + net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		t.Fatalf("connect stale stream creator: %v", err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatalf("jetstream context: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	primary := tierStreams[defaultTier()]
	staleSubject := "tasks.RAGFLOW.stale"
	if _, err = js.CreateStream(ctx, jetstream.StreamConfig{
		Name:      primary.streamName,
		Subjects:  []string{staleSubject},
		Retention: jetstream.WorkQueuePolicy,
		Storage:   jetstream.FileStorage,
	}); err != nil {
		t.Fatalf("create stream with stale subject: %v", err)
	}
	// Precondition: the new subject has no stream behind it, which is exactly
	// what the deployment sees after a rename.
	if err = natsPublishOnce(ctx, js, primary.subjects[0]); !errors.Is(err, jetstream.ErrNoStreamResponse) {
		t.Fatalf("precondition: publish to %q = %v, want ErrNoStreamResponse", primary.subjects[0], err)
	}

	engine := NewNatsEngine(host, port)
	if err := engine.Init(); err != nil {
		t.Fatalf("Init over stale-subject stream: %v", err)
	}

	info, err := engine.streams[defaultTier()].Info(ctx)
	if err != nil {
		t.Fatalf("stream info after migration: %v", err)
	}
	if !equalSubjects(info.Config.Subjects, primary.subjects) {
		t.Fatalf("Subjects after migration = %v, want %v", info.Config.Subjects, primary.subjects)
	}

	// The regression guard: publishing to the lane's current subject must now
	// land a message instead of returning "no response from stream".
	if err := engine.PublishTask(primary.subjects[0], []byte(`{"task_id":"stale-1","task_type":"ingestion_task"}`)); err != nil {
		t.Fatalf("PublishTask(%q) after subject migration: %v", primary.subjects[0], err)
	}
	if info, err = engine.streams[defaultTier()].Info(ctx); err != nil {
		t.Fatalf("stream info after publish: %v", err)
	} else if info.State.Msgs != 1 {
		t.Fatalf("stream holds %d messages, want 1", info.State.Msgs)
	}
}

// natsPublishOnce publishes directly through a JetStream handle so the test can
// assert the pre-migration failure mode without going through PublishTask's
// retry/context handling.
func natsPublishOnce(ctx context.Context, js jetstream.JetStream, subject string) error {
	pubCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := js.Publish(pubCtx, subject, []byte("{}"))
	return err
}

// TestInitConsumerSetsAckWaitAndBackOff: the consumer must carry an explicit
// redelivery schedule (AckWait + BackOff) so unacked messages are retried on
// a paced backoff instead of the broker default.
func TestInitConsumerSetsAckWaitAndBackOff(t *testing.T) {
	host, port := newEmbeddedNatsServer(t)
	engine := NewNatsEngine(host, port)
	if err := engine.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := engine.InitConsumer(common.DefaultTierSubject()); err != nil {
		t.Fatalf("InitConsumer: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	info, err := engine.consumer.Info(ctx)
	if err != nil {
		t.Fatalf("consumer info: %v", err)
	}
	wantBackOff := []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second, 60 * time.Second}
	if len(info.Config.BackOff) != len(wantBackOff) {
		t.Fatalf("BackOff = %v, want %v", info.Config.BackOff, wantBackOff)
	}
	for i, d := range wantBackOff {
		if info.Config.BackOff[i] != d {
			t.Fatalf("BackOff[%d] = %v, want %v", i, info.Config.BackOff[i], d)
		}
	}
	// The server normalizes AckWait to BackOff[0] when BackOff is present;
	// anything else means the schedule was not persisted as configured.
	if got := info.Config.AckWait; got != wantBackOff[0] {
		t.Fatalf("AckWait = %v, want %v (server-normalized to BackOff[0])", got, wantBackOff[0])
	}
}
