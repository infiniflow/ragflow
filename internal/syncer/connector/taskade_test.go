package connector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// taskadeFakeAPI serves the Taskade REST API v1 routes the connector reads.
type taskadeFakeAPI struct {
	mu         sync.Mutex
	workspaces []taskadeSpace
	folders    map[string][]taskadeSpace
	projects   map[string][]taskadeProject
	tasks      map[string][]taskadeTask
	notes      map[string]string
	status     map[string]int
	failOnce   map[string]int
	pageSize   int
	requests   []string
}

func newTaskadeFakeAPI() *taskadeFakeAPI {
	return &taskadeFakeAPI{
		workspaces: []taskadeSpace{{ID: "ws1", Name: "Team"}},
		folders: map[string][]taskadeSpace{
			"ws1": {{ID: "ws1", Name: "Home"}, {ID: "f2", Name: "Marketing"}},
		},
		projects: map[string][]taskadeProject{
			"ws1": {{ID: "p1", Name: "Roadmap"}},
			"f2":  {{ID: "p2", Name: "Launch plan", Completed: true}},
		},
		tasks: map[string][]taskadeTask{
			"p1": {
				{ID: "r1", Text: "Roadmap"},
				{ID: "t1", Text: "Plan Q1", ParentID: "r1"},
				{ID: "t2", Text: "Hire 2 engineers", ParentID: "t1", Completed: true},
				{ID: "t3", Text: "Café menu für Montag", ParentID: "t1"},
				{ID: "t4", Text: "Ship docs", ParentID: "r1"},
			},
			"p2": {
				{ID: "r2", Text: "Launch plan"},
				{ID: "u1", Text: "Write the post", ParentID: "r2"},
			},
		},
		notes:    map[string]string{"p1/t1": "Budget is fixed.\nAsk finance first.", "p2/u1": "Draft is in review."},
		status:   map[string]int{},
		failOnce: map[string]int{},
		pageSize: 1000,
	}
}

func (f *taskadeFakeAPI) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		path := strings.TrimPrefix(r.URL.Path, "/api/v1/")
		f.requests = append(f.requests, path)
		if r.Header.Get("Authorization") != "Bearer tskdp_test" {
			writeTaskadeError(w, http.StatusUnauthorized, "UNAUTHORIZED")
			return
		}
		if status := f.failOnce[path]; status != 0 {
			delete(f.failOnce, path)
			w.Header().Set("Retry-After", "0")
			writeTaskadeError(w, status, "TRY_AGAIN")
			return
		}
		if status := f.status[path]; status != 0 {
			w.Header().Set("Retry-After", "0")
			writeTaskadeError(w, status, http.StatusText(status))
			return
		}
		parts := strings.Split(path, "/")
		switch {
		case path == "workspaces":
			writeTaskadeJSON(w, map[string]any{"ok": true, "items": f.workspaces})
		case len(parts) == 3 && parts[0] == "workspaces" && parts[2] == "folders":
			writeTaskadeJSON(w, map[string]any{"ok": true, "items": f.folders[parts[1]]})
		case len(parts) == 3 && parts[0] == "folders" && parts[2] == "projects":
			writeTaskadeJSON(w, map[string]any{"ok": true, "items": f.projects[parts[1]]})
		case len(parts) == 3 && parts[0] == "projects" && parts[2] == "tasks":
			if r.URL.Query().Get("limit") == "" {
				t.Errorf("task listing without limit: %s", r.URL.String())
			}
			all := f.tasks[parts[1]]
			start := 0
			if after := r.URL.Query().Get("after"); after != "" {
				for index, task := range all {
					if task.ID == after {
						start = index + 1
					}
				}
			}
			end := min(start+f.pageSize, len(all))
			var next any
			if end < len(all) {
				next = all[end-1].ID
			}
			writeTaskadeJSON(w, map[string]any{"ok": true, "items": all[start:end], "hasMore": end < len(all), "nextCursor": next})
		case len(parts) == 5 && parts[0] == "projects" && parts[4] == "note":
			note, ok := f.notes[parts[1]+"/"+parts[3]]
			if !ok {
				writeTaskadeError(w, http.StatusNotFound, "NOT_FOUND")
				return
			}
			writeTaskadeJSON(w, map[string]any{"ok": true, "item": map[string]any{"type": "text/markdown", "value": note}})
		default:
			t.Errorf("unexpected Taskade API path %q", path)
			writeTaskadeError(w, http.StatusNotFound, "NOT_FOUND")
		}
	})
}

func (f *taskadeFakeAPI) requestCount(predicate func(string) bool) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for _, path := range f.requests {
		if predicate(path) {
			count++
		}
	}
	return count
}

func writeTaskadeJSON(w http.ResponseWriter, payload any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}

func writeTaskadeError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "message": code + " message", "code": code, "statusMessage": http.StatusText(status)})
}

func taskadeTestConnector(t *testing.T, api *taskadeFakeAPI, config map[string]any) *TaskadeConnector {
	t.Helper()
	server := httptest.NewServer(api.handler(t))
	t.Cleanup(server.Close)
	if config == nil {
		config = map[string]any{}
	}
	if _, ok := config["credentials"]; !ok {
		config["credentials"] = map[string]any{"taskade_api_token": "tskdp_test"}
	}
	connector, err := NewTaskadeConnector(config)
	if err != nil {
		t.Fatalf("NewTaskadeConnector failed: %v", err)
	}
	connector.apiBaseURL = server.URL + "/api/v1"
	connector.httpClient = server.Client()
	connector.minInterval = 0
	connector.pacer = &taskadePacer{}
	return connector
}

func taskadeSyncAll(t *testing.T, connector *TaskadeConnector, request SyncRequest) ([]SourceDocument, []*SyncCheckpoint) {
	t.Helper()
	session, err := connector.OpenSync(context.Background(), request)
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	defer session.Close()
	var documents []SourceDocument
	var checkpoints []*SyncCheckpoint
	for {
		batch, err := session.NextBatch(context.Background())
		if errors.Is(err, io.EOF) {
			return documents, checkpoints
		}
		if err != nil {
			t.Fatalf("NextBatch failed: %v", err)
		}
		documents = append(documents, batch.Documents...)
		checkpoints = append(checkpoints, batch.Checkpoint)
	}
}

func TestTaskadeConnectorConfigParsing(t *testing.T) {
	connector, err := NewTaskadeConnector(map[string]any{
		"workspace_ids":   "ws1, ws2\nws1",
		"include_notes":   "false",
		"sync_batch_size": 7,
		"credentials":     map[string]any{"taskade_api_token": " tskdp_test "},
	})
	if err != nil {
		t.Fatalf("NewTaskadeConnector failed: %v", err)
	}
	if connector.token != "tskdp_test" {
		t.Fatalf("token = %q", connector.token)
	}
	if strings.Join(connector.workspaceIDs, ",") != "ws1,ws2" {
		t.Fatalf("workspace ids = %#v", connector.workspaceIDs)
	}
	if connector.includeNotes {
		t.Fatal("include_notes = true, want false")
	}
	if connector.batchSize != 7 {
		t.Fatalf("batch size = %d, want 7", connector.batchSize)
	}
	if connector.minInterval != taskadeMinRequestInterval {
		t.Fatalf("min interval = %s, want %s", connector.minInterval, taskadeMinRequestInterval)
	}

	defaults, _ := NewTaskadeConnector(map[string]any{"workspace_ids": []any{"ws3", " "}})
	if !defaults.includeNotes || defaults.batchSize != taskadeDefaultBatchSize {
		t.Fatalf("defaults = include notes %v, batch size %d", defaults.includeNotes, defaults.batchSize)
	}
	if strings.Join(defaults.workspaceIDs, ",") != "ws3" {
		t.Fatalf("list workspace ids = %#v", defaults.workspaceIDs)
	}
}

func TestTaskadeConnectorValidate(t *testing.T) {
	api := newTaskadeFakeAPI()
	if err := taskadeTestConnector(t, api, nil).Validate(context.Background()); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	missing, _ := NewTaskadeConnector(map[string]any{})
	var credErr *ConnectorMissingCredentialError
	if err := missing.Validate(context.Background()); !errors.As(err, &credErr) {
		t.Fatalf("missing token error = %T %v, want ConnectorMissingCredentialError", err, err)
	}

	badToken := taskadeTestConnector(t, newTaskadeFakeAPI(), map[string]any{"credentials": map[string]any{"taskade_api_token": "tskdp_wrong"}})
	if err := badToken.Validate(context.Background()); !errors.As(err, &credErr) {
		t.Fatalf("bad token error = %T %v, want ConnectorMissingCredentialError", err, err)
	}

	unknown := taskadeTestConnector(t, newTaskadeFakeAPI(), map[string]any{"workspace_ids": "ws9"})
	var validationErr *ConnectorValidationError
	if err := unknown.Validate(context.Background()); !errors.As(err, &validationErr) || !strings.Contains(err.Error(), "ws9") {
		t.Fatalf("unknown workspace error = %T %v, want ConnectorValidationError naming ws9", err, err)
	}
}

func TestTaskadeConnectorValidateConnectorSetting(t *testing.T) {
	api := newTaskadeFakeAPI()
	base := taskadeTestConnector(t, api, nil)
	err := base.ValidateConnectorSetting(context.Background(), map[string]any{
		"credentials": map[string]any{"taskade_api_token": "tskdp_test"},
	})
	if err != nil {
		t.Fatalf("ValidateConnectorSetting failed: %v", err)
	}
	err = base.ValidateConnectorSetting(context.Background(), map[string]any{
		"credentials": map[string]any{"taskade_api_token": "tskdp_wrong"},
	})
	var credErr *ConnectorMissingCredentialError
	if !errors.As(err, &credErr) {
		t.Fatalf("ValidateConnectorSetting error = %T %v, want ConnectorMissingCredentialError", err, err)
	}
}

func TestTaskadeConnectorFullSync(t *testing.T) {
	api := newTaskadeFakeAPI()
	connector := taskadeTestConnector(t, api, map[string]any{"batch_size": 1})
	windowEnd := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	documents, checkpoints := taskadeSyncAll(t, connector, SyncRequest{FromBeginning: true, WindowEnd: windowEnd})

	if len(documents) != 2 {
		t.Fatalf("documents = %d, want 2", len(documents))
	}
	roadmap := documents[0]
	if roadmap.SourceID != "taskade:p1" || roadmap.SemanticIdentifier != "Team / Roadmap" || roadmap.Extension != ".md" {
		t.Fatalf("roadmap document = %q %q %q", roadmap.SourceID, roadmap.SemanticIdentifier, roadmap.Extension)
	}
	want := "# Roadmap\n\n" +
		"- Plan Q1\n\n" +
		"  Budget is fixed.\n  Ask finance first.\n\n" +
		"  - [x] Hire 2 engineers\n" +
		"  - Café menu für Montag\n" +
		"- Ship docs\n"
	if string(roadmap.Blob) != want {
		t.Fatalf("roadmap blob =\n%s\nwant\n%s", roadmap.Blob, want)
	}
	if roadmap.SizeBytes != int64(len(want)) || !roadmap.UpdatedAt.Equal(windowEnd) {
		t.Fatalf("roadmap size %d, updated %s", roadmap.SizeBytes, roadmap.UpdatedAt)
	}
	if roadmap.Metadata["url"] != "https://www.taskade.com/d/p1" || roadmap.Metadata["folder_name"] != "Home" || roadmap.Metadata["completed"] != "false" {
		t.Fatalf("roadmap metadata = %#v", roadmap.Metadata)
	}

	launch := documents[1]
	if launch.SemanticIdentifier != "Team / Marketing / Launch plan" || launch.Metadata["completed"] != "true" {
		t.Fatalf("launch document = %q %#v", launch.SemanticIdentifier, launch.Metadata)
	}
	if !strings.Contains(string(launch.Blob), "- Write the post\n\n  Draft is in review.\n") {
		t.Fatalf("launch blob = %q", launch.Blob)
	}

	if len(checkpoints) != 2 || checkpoints[0].SourceID != "taskade:p1" || checkpoints[1].Cursor != "taskade:p2" {
		t.Fatalf("checkpoints = %#v", checkpoints)
	}
	noteCalls := api.requestCount(func(path string) bool { return strings.HasSuffix(path, "/note") })
	if noteCalls != 7 {
		t.Fatalf("note requests = %d, want one for each of the 7 tasks", noteCalls)
	}
}

func TestTaskadeConnectorIncrementalSyncListsEverythingWithStableFingerprints(t *testing.T) {
	api := newTaskadeFakeAPI()
	connector := taskadeTestConnector(t, api, nil)
	windowStart := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	first, _ := taskadeSyncAll(t, connector, SyncRequest{WindowStart: &windowStart, WindowEnd: windowStart.Add(time.Hour)})
	second, _ := taskadeSyncAll(t, connector, SyncRequest{WindowStart: &windowStart, WindowEnd: windowStart.Add(2 * time.Hour)})
	if len(first) != 2 || len(second) != 2 {
		t.Fatalf("documents = %d then %d, want 2 each", len(first), len(second))
	}
	if first[0].Fingerprint == "" || first[0].Fingerprint != second[0].Fingerprint {
		t.Fatalf("unchanged project fingerprint changed: %q then %q", first[0].Fingerprint, second[0].Fingerprint)
	}

	api.mu.Lock()
	api.notes["p1/t4"] = "New note"
	api.mu.Unlock()
	third, _ := taskadeSyncAll(t, connector, SyncRequest{FromBeginning: true})
	if third[0].Fingerprint == first[0].Fingerprint {
		t.Fatal("fingerprint did not change after a note edit")
	}
	if third[1].Fingerprint != first[1].Fingerprint {
		t.Fatal("fingerprint of an unchanged project changed")
	}
}

func TestTaskadeConnectorTaskPagination(t *testing.T) {
	api := newTaskadeFakeAPI()
	api.pageSize = 2
	connector := taskadeTestConnector(t, api, map[string]any{"include_notes": false})
	documents, _ := taskadeSyncAll(t, connector, SyncRequest{FromBeginning: true})
	if !strings.Contains(string(documents[0].Blob), "- Ship docs") {
		t.Fatalf("last page task missing: %q", documents[0].Blob)
	}
	if strings.Contains(string(documents[0].Blob), "Budget") {
		t.Fatalf("note synced with include_notes false: %q", documents[0].Blob)
	}
	pages := api.requestCount(func(path string) bool { return path == "projects/p1/tasks" })
	if pages != 3 {
		t.Fatalf("task page requests for p1 = %d, want 3", pages)
	}
	if notes := api.requestCount(func(path string) bool { return strings.HasSuffix(path, "/note") }); notes != 0 {
		t.Fatalf("note requests = %d with include_notes false", notes)
	}
}

func TestTaskadeConnectorWorkspaceFilter(t *testing.T) {
	api := newTaskadeFakeAPI()
	api.workspaces = append(api.workspaces, taskadeSpace{ID: "ws2", Name: "Other"})
	api.folders["ws2"] = []taskadeSpace{{ID: "ws2", Name: "Home"}}
	api.projects["ws2"] = []taskadeProject{{ID: "p3", Name: "Private"}}
	api.tasks["p3"] = []taskadeTask{{ID: "r3", Text: "Private"}}

	connector := taskadeTestConnector(t, api, map[string]any{"workspace_ids": "ws2", "include_notes": false})
	documents, _ := taskadeSyncAll(t, connector, SyncRequest{FromBeginning: true})
	if len(documents) != 1 || documents[0].SourceID != "taskade:p3" || documents[0].Metadata["workspace_name"] != "Other" {
		t.Fatalf("filtered documents = %#v", documents)
	}
	if calls := api.requestCount(func(path string) bool { return path == "workspaces/ws1/folders" }); calls != 0 {
		t.Fatalf("unselected workspace was listed %d times", calls)
	}
}

func TestTaskadeConnectorResume(t *testing.T) {
	api := newTaskadeFakeAPI()
	connector := taskadeTestConnector(t, api, map[string]any{"batch_size": 1})
	documents, _ := taskadeSyncAll(t, connector, SyncRequest{FromBeginning: true, Resume: &SyncCheckpoint{Cursor: "taskade:p1", SourceID: "taskade:p1"}})
	if len(documents) != 1 || documents[0].SourceID != "taskade:p2" {
		t.Fatalf("resumed documents = %#v", documents)
	}
	if calls := api.requestCount(func(path string) bool { return path == "projects/p1/tasks" }); calls != 0 {
		t.Fatalf("committed project p1 was read again %d times", calls)
	}

	// The API can list an edited project first; resume still continues after the anchor.
	api.mu.Lock()
	api.projects["ws1"] = []taskadeProject{{ID: "p3", Name: "Edited"}, {ID: "p1", Name: "Roadmap"}}
	api.tasks["p3"] = []taskadeTask{{ID: "r3", Text: "Edited"}}
	api.mu.Unlock()
	reordered, _ := taskadeSyncAll(t, connector, SyncRequest{FromBeginning: true, Resume: &SyncCheckpoint{SourceID: "taskade:p1"}})
	if len(reordered) != 2 || reordered[0].SourceID != "taskade:p2" || reordered[1].SourceID != "taskade:p3" {
		t.Fatalf("resumed documents after a reorder = %v", reordered)
	}

	session, err := connector.OpenSync(context.Background(), SyncRequest{Resume: &SyncCheckpoint{SourceID: "taskade:gone"}})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	if _, err := session.NextBatch(context.Background()); !errors.Is(err, ErrSyncResumeInvalid) {
		t.Fatalf("missing anchor error = %v, want ErrSyncResumeInvalid", err)
	}
	if _, err := connector.OpenSync(context.Background(), SyncRequest{Resume: &SyncCheckpoint{Cursor: "other"}}); !errors.Is(err, ErrSyncResumeInvalid) {
		t.Fatalf("foreign anchor error = %v, want ErrSyncResumeInvalid", err)
	}
}

func TestTaskadeConnectorSkipsUnreadableFolderAndProject(t *testing.T) {
	api := newTaskadeFakeAPI()
	api.status["folders/f2/projects"] = http.StatusForbidden
	api.projects["ws1"] = append(api.projects["ws1"], taskadeProject{ID: "p9", Name: "Deleted"})
	api.status["projects/p9/tasks"] = http.StatusNotFound
	connector := taskadeTestConnector(t, api, map[string]any{"include_notes": false})
	documents, _ := taskadeSyncAll(t, connector, SyncRequest{FromBeginning: true})
	if len(documents) != 1 || documents[0].SourceID != "taskade:p1" {
		t.Fatalf("documents = %#v, want only p1", documents)
	}
}

func TestTaskadeConnectorStopsOnServerError(t *testing.T) {
	api := newTaskadeFakeAPI()
	api.status["projects/p1/tasks"] = http.StatusBadGateway
	connector := taskadeTestConnector(t, api, nil)
	session, err := connector.OpenSync(context.Background(), SyncRequest{FromBeginning: true})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	_, err = session.NextBatch(context.Background())
	if taskadeStatus(err) != http.StatusBadGateway {
		t.Fatalf("NextBatch error = %v, want HTTP 502", err)
	}
	if calls := api.requestCount(func(path string) bool { return path == "projects/p1/tasks" }); calls != taskadeRetryCount {
		t.Fatalf("task requests = %d, want %d attempts", calls, taskadeRetryCount)
	}
}

func TestTaskadeConnectorRetriesRateLimit(t *testing.T) {
	api := newTaskadeFakeAPI()
	api.failOnce["workspaces"] = http.StatusTooManyRequests
	api.failOnce["projects/p2/tasks"] = http.StatusServiceUnavailable
	connector := taskadeTestConnector(t, api, map[string]any{"include_notes": false})
	documents, _ := taskadeSyncAll(t, connector, SyncRequest{FromBeginning: true})
	if len(documents) != 2 {
		t.Fatalf("documents = %d, want 2 after retries", len(documents))
	}
	if calls := api.requestCount(func(path string) bool { return path == "workspaces" }); calls != 2 {
		t.Fatalf("workspace requests = %d, want 2", calls)
	}
}

func TestTaskadeConnectorValidateReportsRateLimitBeforeTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		writeTaskadeError(w, http.StatusTooManyRequests, "TOO_MANY_REQUESTS")
	}))
	t.Cleanup(server.Close)
	connector, _ := NewTaskadeConnector(map[string]any{})
	connector.apiBaseURL = server.URL
	connector.httpClient = server.Client()
	connector.minInterval = 0
	connector.pacer = &taskadePacer{}
	started := time.Now()
	err := connector.ValidateConnectorSetting(context.Background(), map[string]any{
		"credentials": map[string]any{"taskade_api_token": "tskdp_test"},
	})
	var validationErr *ConnectorValidationError
	if !errors.As(err, &validationErr) || !strings.Contains(err.Error(), "rate limit") {
		t.Fatalf("ValidateConnectorSetting error = %T %v, want the rate limit error", err, err)
	}
	if elapsed := time.Since(started); elapsed > connectorSettingValidationTimeout {
		t.Fatalf("validation took %s", elapsed)
	}
}

func TestTaskadeRetryAfter(t *testing.T) {
	response := &http.Response{Header: http.Header{}}
	response.Header.Set("Retry-After", "7")
	if got := taskadeRetryAfter(response, time.Second); got != 7*time.Second {
		t.Fatalf("Retry-After seconds = %s", got)
	}
	response.Header.Set("Retry-After", "3600")
	if got := taskadeRetryAfter(response, time.Second); got != taskadeMaxRetryDelay {
		t.Fatalf("Retry-After cap = %s", got)
	}
	response.Header.Del("Retry-After")
	if got := taskadeRetryAfter(response, time.Second); got != time.Second {
		t.Fatalf("Retry-After fallback = %s", got)
	}
}

func TestTaskadeConnectorPacesRequestsAcrossConnectors(t *testing.T) {
	api := newTaskadeFakeAPI()
	first := taskadeTestConnector(t, api, nil)
	second := taskadeTestConnector(t, api, nil)
	if fresh, _ := NewTaskadeConnector(map[string]any{}); fresh.pacer != taskadeSharedPacer {
		t.Fatal("a new connector does not use the shared pacer")
	}
	shared := &taskadePacer{}
	for _, connector := range []*TaskadeConnector{first, second} {
		connector.pacer = shared
		connector.minInterval = 30 * time.Millisecond
	}
	started := time.Now()
	for _, connector := range []*TaskadeConnector{first, second, first} {
		if _, err := connector.selectWorkspaces(context.Background()); err != nil {
			t.Fatalf("selectWorkspaces failed: %v", err)
		}
	}
	if elapsed := time.Since(started); elapsed < 60*time.Millisecond {
		t.Fatalf("3 requests from two connectors took %s, want at least 2 intervals", elapsed)
	}

	// A caller that already holds a slot is held back by a cooldown that starts while it waits.
	pacer := &taskadePacer{}
	pacer.next = time.Now().Add(20 * time.Millisecond)
	done := make(chan time.Duration, 1)
	started = time.Now()
	go func() {
		_ = pacer.wait(context.Background(), 0)
		done <- time.Since(started)
	}()
	time.Sleep(5 * time.Millisecond)
	pacer.holdOff(100 * time.Millisecond)
	if elapsed := <-done; elapsed < 90*time.Millisecond {
		t.Fatalf("a waiting caller went out %s after the start, inside the cooldown", elapsed)
	}
}

func TestTaskadeConnectorNotesThatCannotFitTheTaskTimeout(t *testing.T) {
	api := newTaskadeFakeAPI()
	connector := taskadeTestConnector(t, api, nil)
	connector.minInterval = time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ref := taskadeProjectRef{project: taskadeProject{ID: "p1", Name: "Roadmap"}, workspace: taskadeSpace{ID: "ws1"}, folder: taskadeSpace{ID: "ws1"}}

	// Later in a run: stop before the project, so a retry starts there with a fresh timeout.
	if _, _, err := connector.projectDocument(ctx, ref, time.Now(), false); !errors.Is(err, errTaskadeOutOfTime) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("projectDocument error = %v, want errTaskadeOutOfTime", err)
	}
	// First in a run: a retry could not do better, so the project goes without notes.
	document, ok, err := connector.projectDocument(ctx, ref, time.Now(), true)
	if err != nil || !ok {
		t.Fatalf("projectDocument = %v, %v", ok, err)
	}
	if strings.Contains(string(document.Blob), "Budget") {
		t.Fatalf("notes of a 5 task project were read with 3 seconds left: %q", document.Blob)
	}
	if calls := api.requestCount(func(path string) bool { return strings.HasSuffix(path, "/note") }); calls != 0 {
		t.Fatalf("note requests = %d, want none", calls)
	}
}

func TestTaskadeConnectorStopsTheBatchBeforeAProjectThatCannotFit(t *testing.T) {
	api := newTaskadeFakeAPI()
	many := []taskadeTask{{ID: "r2", Text: "Launch plan"}}
	for i := range 999 {
		many = append(many, taskadeTask{ID: fmt.Sprintf("x%d", i), Text: "step", ParentID: "r2"})
	}
	api.tasks["p2"] = many
	connector := taskadeTestConnector(t, api, map[string]any{"batch_size": 4})
	connector.minInterval = 5 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	session, err := connector.OpenSync(ctx, SyncRequest{FromBeginning: true})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	batch, err := session.NextBatch(ctx)
	if err != nil || len(batch.Documents) != 1 || batch.Checkpoint.SourceID != "taskade:p1" {
		t.Fatalf("first batch = %d documents, checkpoint %+v, err %v; want p1 alone", len(batch.Documents), batch.Checkpoint, err)
	}
	if _, err := session.NextBatch(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second batch error = %v, want a deadline the runner retries", err)
	}
}

func TestTaskadeFingerprintFollowsTheLocation(t *testing.T) {
	api := newTaskadeFakeAPI()
	connector := taskadeTestConnector(t, api, map[string]any{"include_notes": false})
	ref := taskadeProjectRef{project: taskadeProject{ID: "p2", Name: "Launch plan"}, workspace: taskadeSpace{ID: "ws1", Name: "Team"}, folder: taskadeSpace{ID: "f2", Name: "Marketing"}}
	before, _, _ := connector.projectDocument(context.Background(), ref, time.Now(), true)
	ref.folder.ID = "f3"
	after, _, _ := connector.projectDocument(context.Background(), ref, time.Now(), true)
	if before.Fingerprint == after.Fingerprint {
		t.Fatal("moving a project to a folder of the same name kept its fingerprint")
	}
}

func TestTaskadeConnectorPrune(t *testing.T) {
	api := newTaskadeFakeAPI()
	connector := taskadeTestConnector(t, api, map[string]any{"batch_size": 1})
	session, err := connector.OpenPrune(context.Background(), PruneRequest{})
	if err != nil {
		t.Fatalf("OpenPrune failed: %v", err)
	}
	var ids []string
	for {
		batch, err := session.NextBatch(context.Background())
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("prune NextBatch failed: %v", err)
		}
		for _, document := range batch.Documents {
			ids = append(ids, document.SourceID)
		}
	}
	if strings.Join(ids, ",") != "taskade:p1,taskade:p2" {
		t.Fatalf("prune ids = %v", ids)
	}
	if calls := api.requestCount(func(path string) bool { return strings.HasPrefix(path, "projects/") }); calls != 0 {
		t.Fatalf("prune read %d task or note routes, want none", calls)
	}

	empty := newTaskadeFakeAPI()
	empty.projects = map[string][]taskadeProject{}
	if _, err := taskadeTestConnector(t, empty, nil).OpenPrune(context.Background(), PruneRequest{}); !errors.Is(err, ErrPruneUnsupported) {
		t.Fatalf("empty listing prune error = %v, want ErrPruneUnsupported", err)
	}

	failing := newTaskadeFakeAPI()
	failing.status["workspaces/ws1/folders"] = http.StatusUnauthorized
	if _, err := taskadeTestConnector(t, failing, nil).OpenPrune(context.Background(), PruneRequest{}); taskadeStatus(err) != http.StatusUnauthorized {
		t.Fatalf("failed listing prune error = %v, want HTTP 401", err)
	}
}

func TestTaskadeProjectMarkdownKeepsOrphansAndCycles(t *testing.T) {
	got := taskadeProjectMarkdown("Notes", []taskadeTask{
		{ID: "a", Text: "First root"},
		{ID: "b", Text: "Orphan", ParentID: "missing"},
		{ID: "c", Text: "Loop one", ParentID: "d"},
		{ID: "d", Text: "Loop two", ParentID: "c"},
		{ID: "e", Text: "Line one\nline two", ParentID: "a"},
	}, map[string]string{"a": "Root note"})
	want := "# Notes\n\n" +
		"- First root\n\n" +
		"  Root note\n\n" +
		"  - Line one\n    line two\n" +
		"- Orphan\n" +
		"- Loop one\n" +
		"  - Loop two\n"
	if got != want {
		t.Fatalf("markdown =\n%s\nwant\n%s", got, want)
	}
}

func TestRegisterBuiltInsIncludesTaskade(t *testing.T) {
	registry := NewRegistry()
	RegisterBuiltIns(registry)
	connector, err := registry.OpenFromConfig("taskade", map[string]any{"credentials": map[string]any{"taskade_api_token": "tskdp_test"}})
	if err != nil {
		t.Fatalf("OpenFromConfig failed: %v", err)
	}
	if _, ok := connector.(SettingValidator); !ok {
		t.Fatalf("taskade connector %T does not validate settings", connector)
	}
}
