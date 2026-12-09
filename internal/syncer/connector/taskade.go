//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package connector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"ragflow/internal/common"
)

const (
	taskadeDefaultBatchSize    = 4
	taskadeAPIBaseURL          = "https://www.taskade.com/api/v1"
	taskadeProjectURLBase      = "https://www.taskade.com/d/"
	taskadeRequestTimeout      = 60 * time.Second
	taskadeRetryCount          = 4
	taskadeRetryBaseDelay      = 2 * time.Second
	taskadeMaxRetryDelay       = 60 * time.Second
	taskadeMaxJSONResponseSize = 32 * 1024 * 1024
	taskadeTaskPageSize        = 1000
	taskadeSourcePrefix        = "taskade:"
	// The REST API allows 30 to 40 requests per minute for each IP address,
	// so requests are spaced to stay under the lower bound.
	taskadeMinRequestInterval = 2 * time.Second
)

// TaskadeConnector reads Taskade projects, with their tasks and task notes,
// through the Taskade REST API v1. Each project becomes one Markdown document.
//
// The API has no updated-since filter and returns no edit times, so every sync
// lists every project in the selected workspaces. The runner skips unchanged
// projects by fingerprint.
type TaskadeConnector struct {
	token        string
	workspaceIDs []string
	includeNotes bool
	batchSize    int
	apiBaseURL   string
	httpClient   *http.Client
	minInterval  time.Duration
	pacer        *taskadePacer

	doJSON func(ctx context.Context, apiPath string, query url.Values, out any) error
}

// taskadePacer hands out request slots. The rate limit counts every request
// from one IP address, so every Taskade connector in the process shares one
// pacer, and a 429 holds all of them back for its Retry-After.
type taskadePacer struct {
	mu       sync.Mutex
	next     time.Time
	cooldown time.Time
}

var taskadeSharedPacer = &taskadePacer{}

// wait blocks until a free slot outside any cooldown, and reserves the slot
// after it. A cooldown that starts while a caller waits holds that caller too.
func (p *taskadePacer) wait(ctx context.Context, interval time.Duration) error {
	for {
		p.mu.Lock()
		now := time.Now()
		if p.cooldown.After(now) {
			until := p.cooldown
			p.mu.Unlock()
			if err := taskadeSleep(ctx, time.Until(until)); err != nil {
				return err
			}
			continue
		}
		slot := p.next
		if slot.Before(now) {
			slot = now
		}
		p.next = slot.Add(interval)
		p.mu.Unlock()
		if err := taskadeSleep(ctx, time.Until(slot)); err != nil {
			return err
		}
		p.mu.Lock()
		cooling := p.cooldown.After(time.Now())
		p.mu.Unlock()
		if !cooling {
			return nil
		}
	}
}

// holdOff keeps every caller back until now plus delay.
func (p *taskadePacer) holdOff(delay time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if until := time.Now().Add(delay); until.After(p.cooldown) {
		p.cooldown = until
	}
}

func taskadeSleep(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(delay):
		return nil
	}
}

// errTaskadeOutOfTime stops a sync run before a project whose note reads need
// more time than the run has left. It wraps context.DeadlineExceeded, so the
// task is retried and resumes at that project with a fresh timeout.
var errTaskadeOutOfTime = fmt.Errorf("Taskade project notes need more time than this sync run has left: %w", context.DeadlineExceeded)

type taskadeAPIError struct {
	Status  int
	Code    string
	Message string
}

func (e *taskadeAPIError) Error() string {
	return fmt.Sprintf("Taskade API returned HTTP %d: %s", e.Status, firstNonEmpty(e.Message, e.Code, http.StatusText(e.Status)))
}

type taskadeSpace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type taskadeProject struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Completed bool   `json:"completed"`
}

type taskadeTask struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	ParentID  string `json:"parentId"`
	Completed bool   `json:"completed"`
}

type taskadeNote struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type taskadeSpaceList struct {
	Items []*taskadeSpace `json:"items"`
}

type taskadeProjectList struct {
	Items []*taskadeProject `json:"items"`
}

type taskadeTaskPage struct {
	Items      []taskadeTask `json:"items"`
	HasMore    bool          `json:"hasMore"`
	NextCursor *string       `json:"nextCursor"`
}

type taskadeNoteResponse struct {
	Item *taskadeNote `json:"item"`
}

// taskadeProjectRef is one listed project with the names that place it.
type taskadeProjectRef struct {
	project   taskadeProject
	workspace taskadeSpace
	folder    taskadeSpace
}

// NewTaskadeConnector creates a Taskade connector from the connector config map.
func NewTaskadeConnector(config map[string]any) (*TaskadeConnector, error) {
	credentials := configAnyMap(config["credentials"])
	connector := &TaskadeConnector{
		token:        strings.TrimSpace(stringConfig(credentials["taskade_api_token"])),
		workspaceIDs: taskadeIDList(config["workspace_ids"]),
		includeNotes: configBoolDefault(config["include_notes"], true),
		batchSize:    configInt(firstNonEmpty(stringConfig(config["sync_batch_size"]), stringConfig(config["batch_size"])), taskadeDefaultBatchSize),
		apiBaseURL:   taskadeAPIBaseURL,
		httpClient:   &http.Client{Timeout: taskadeRequestTimeout},
		minInterval:  taskadeMinRequestInterval,
		pacer:        taskadeSharedPacer,
	}
	connector.doJSON = connector.doTaskadeJSON
	return connector, nil
}

// taskadeIDList reads IDs from a comma or newline separated string or a list.
func taskadeIDList(value any) []string {
	var parts []string
	switch typed := value.(type) {
	case nil:
		return nil
	case []any:
		for _, item := range typed {
			parts = append(parts, stringConfig(item))
		}
	case []string:
		parts = typed
	default:
		parts = strings.FieldsFunc(stringConfig(typed), func(r rune) bool { return r == ',' || r == '\n' })
	}
	ids := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, part := range parts {
		id := strings.TrimSpace(part)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids
}

// Validate validates Taskade settings and credentials.
func (c *TaskadeConnector) Validate(ctx context.Context) error {
	if err := c.validateStatic(); err != nil {
		return err
	}
	if _, err := c.selectWorkspaces(ctx); err != nil {
		return classifyTaskadeError(err)
	}
	return nil
}

// ValidateConnectorSetting validates an unsaved Taskade config.
func (c *TaskadeConnector) ValidateConnectorSetting(ctx context.Context, request map[string]any) error {
	ctx, cancel := context.WithTimeout(ctx, connectorSettingValidationTimeout)
	defer cancel()
	candidate, err := NewTaskadeConnector(request)
	if err != nil {
		return err
	}
	if c != nil {
		if c.httpClient != nil {
			candidate.httpClient = c.httpClient
		}
		if c.apiBaseURL != "" {
			candidate.apiBaseURL = c.apiBaseURL
		}
		candidate.minInterval = c.minInterval
		candidate.pacer = c.pacer
	}
	return candidate.Validate(ctx)
}

// OpenSync opens one Taskade sync session.
func (c *TaskadeConnector) OpenSync(ctx context.Context, request SyncRequest) (SyncSession, error) {
	if err := c.validateStatic(); err != nil {
		return nil, err
	}
	session := &taskadeSyncSession{connector: c, request: request, batchSize: c.batchSize}
	if request.Resume != nil {
		sourceID := firstNonEmpty(request.Resume.SourceID, request.Resume.Cursor)
		if !strings.HasPrefix(sourceID, taskadeSourcePrefix) {
			return nil, fmt.Errorf("Taskade sync checkpoint has no project anchor: %w", ErrSyncResumeInvalid)
		}
		session.resumeSourceID = sourceID
	}
	return session, nil
}

// OpenPrune opens one complete Taskade prune snapshot session.
func (c *TaskadeConnector) OpenPrune(ctx context.Context, request PruneRequest) (PruneSession, error) {
	if err := c.validateStatic(); err != nil {
		return nil, err
	}
	projects, err := c.listProjects(ctx)
	if err != nil {
		return nil, err
	}
	if len(projects) == 0 {
		return nil, fmt.Errorf("Taskade lists no projects in the selected workspaces, so the prune is skipped: %w", ErrPruneUnsupported)
	}
	documents := make([]SlimDocument, 0, len(projects))
	for _, ref := range projects {
		documents = append(documents, SlimDocument{SourceID: taskadeSourceID(ref.project.ID)})
	}
	return &taskadePruneSession{documents: documents, batchSize: c.batchSize}, nil
}

func (c *TaskadeConnector) validateStatic() error {
	if c == nil {
		return &ConnectorValidationError{Message: "Taskade connector is nil"}
	}
	if c.token == "" {
		return &ConnectorMissingCredentialError{Message: "Taskade personal access token is required"}
	}
	if c.batchSize <= 0 {
		return &ConnectorValidationError{Message: "Taskade connector batch_size must be a positive integer"}
	}
	if c.apiBaseURL == "" {
		c.apiBaseURL = taskadeAPIBaseURL
	}
	if c.httpClient == nil {
		c.httpClient = &http.Client{Timeout: taskadeRequestTimeout}
	}
	if c.doJSON == nil {
		c.doJSON = c.doTaskadeJSON
	}
	return nil
}

func (c *TaskadeConnector) apiURL(apiPath string, query url.Values) string {
	base := strings.TrimRight(c.apiBaseURL, "/") + "/" + strings.TrimPrefix(apiPath, "/")
	if len(query) == 0 {
		return base
	}
	return base + "?" + query.Encode()
}

func (c *TaskadeConnector) doTaskadeJSON(ctx context.Context, apiPath string, query url.Values, out any) error {
	delay := taskadeRetryBaseDelay
	var lastErr error
	for attempt := 1; attempt <= taskadeRetryCount; attempt++ {
		if c.pacer == nil {
			c.pacer = taskadeSharedPacer
		}
		if err := c.pacer.wait(ctx, c.minInterval); err != nil {
			return err
		}
		requestCtx, cancel := context.WithTimeout(ctx, taskadeRequestTimeout)
		request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, c.apiURL(apiPath, query), nil)
		if err != nil {
			cancel()
			return err
		}
		request.Header.Set("Authorization", "Bearer "+c.token)
		request.Header.Set("Accept", "application/json")

		wait := delay
		response, err := c.httpClient.Do(request)
		if err != nil {
			cancel()
			lastErr = err
		} else {
			body, readErr := io.ReadAll(io.LimitReader(response.Body, taskadeMaxJSONResponseSize+1))
			_ = response.Body.Close()
			cancel()
			if readErr != nil {
				return readErr
			}
			if response.StatusCode >= 400 {
				lastErr = newTaskadeAPIError(response.StatusCode, body)
				if !isTaskadeRetryable(response.StatusCode) {
					return lastErr
				}
				wait = taskadeRetryAfter(response, delay)
				if response.StatusCode == http.StatusTooManyRequests {
					c.pacer.holdOff(wait)
				}
			} else {
				if int64(len(body)) > taskadeMaxJSONResponseSize {
					return fmt.Errorf("Taskade API response exceeds maximum size of %d bytes", taskadeMaxJSONResponseSize)
				}
				return json.Unmarshal(body, out)
			}
		}
		if attempt == taskadeRetryCount {
			break
		}
		// A wait past the deadline (the test-connection timeout) cannot succeed,
		// so report the rate limit or outage instead of a timeout.
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < wait {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		delay = min(delay*2, taskadeMaxRetryDelay)
	}
	return lastErr
}

func newTaskadeAPIError(status int, body []byte) *taskadeAPIError {
	apiErr := &taskadeAPIError{Status: status}
	var payload struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &payload) == nil {
		apiErr.Code = payload.Code
		apiErr.Message = payload.Message
	}
	if apiErr.Message == "" && apiErr.Code == "" {
		apiErr.Message = truncateRunes(strings.TrimSpace(string(body)), 200)
	}
	return apiErr
}

func isTaskadeRetryable(status int) bool {
	return status == http.StatusTooManyRequests || status == http.StatusRequestTimeout || status >= 500
}

func taskadeRetryAfter(response *http.Response, fallback time.Duration) time.Duration {
	value := strings.TrimSpace(response.Header.Get("Retry-After"))
	if seconds, err := strconv.Atoi(value); err == nil && seconds >= 0 {
		return min(time.Duration(seconds)*time.Second, taskadeMaxRetryDelay)
	}
	if retryTime, err := http.ParseTime(value); err == nil {
		return min(max(time.Until(retryTime), 0), taskadeMaxRetryDelay)
	}
	return fallback
}

func taskadeStatus(err error) int {
	var apiErr *taskadeAPIError
	if errors.As(err, &apiErr) {
		return apiErr.Status
	}
	return 0
}

func classifyTaskadeError(err error) error {
	var apiErr *taskadeAPIError
	if !errors.As(err, &apiErr) {
		return err
	}
	switch apiErr.Status {
	case http.StatusUnauthorized:
		return &ConnectorMissingCredentialError{Message: "Taskade personal access token is invalid or expired."}
	case http.StatusForbidden:
		return &ConnectorValidationError{Message: "Taskade personal access token cannot read the requested workspace."}
	case http.StatusTooManyRequests:
		return &ConnectorValidationError{Message: "Taskade rate limit exceeded during validation. Try again in a minute."}
	default:
		return &ConnectorValidationError{Message: fmt.Sprintf("Taskade validation failed (HTTP %d): %s", apiErr.Status, firstNonEmpty(apiErr.Message, apiErr.Code))}
	}
}

// selectWorkspaces returns the workspaces to sync: every workspace the token
// can read, or the configured ones, in listing order.
func (c *TaskadeConnector) selectWorkspaces(ctx context.Context) ([]taskadeSpace, error) {
	var list taskadeSpaceList
	if err := c.doJSON(ctx, "workspaces", nil, &list); err != nil {
		return nil, err
	}
	listed := make([]taskadeSpace, 0, len(list.Items))
	byID := map[string]taskadeSpace{}
	for _, item := range list.Items {
		if item == nil || item.ID == "" {
			continue
		}
		listed = append(listed, *item)
		byID[item.ID] = *item
	}
	if len(c.workspaceIDs) == 0 {
		return listed, nil
	}
	selected := make([]taskadeSpace, 0, len(c.workspaceIDs))
	for _, id := range c.workspaceIDs {
		workspace, ok := byID[id]
		if !ok {
			return nil, &ConnectorValidationError{Message: fmt.Sprintf("Taskade workspace %q was not found, or the token cannot read it.", id)}
		}
		selected = append(selected, workspace)
	}
	return selected, nil
}

// listProjects lists every project of the selected workspaces, sorted by
// project ID: the API does not keep a listing order (an edited project can
// move), and resume needs a stable one. A folder the token cannot read (HTTP
// 403 or 404) is skipped; any other error stops the listing so a partial
// snapshot is never returned.
func (c *TaskadeConnector) listProjects(ctx context.Context) ([]taskadeProjectRef, error) {
	workspaces, err := c.selectWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	var refs []taskadeProjectRef
	seen := map[string]bool{}
	for _, workspace := range workspaces {
		var folders taskadeSpaceList
		if err := c.doJSON(ctx, "workspaces/"+url.PathEscape(workspace.ID)+"/folders", nil, &folders); err != nil {
			return nil, err
		}
		for _, folder := range folders.Items {
			if folder == nil || folder.ID == "" {
				continue
			}
			var projects taskadeProjectList
			if err := c.doJSON(ctx, "folders/"+url.PathEscape(folder.ID)+"/projects", nil, &projects); err != nil {
				if status := taskadeStatus(err); status == http.StatusForbidden || status == http.StatusNotFound {
					common.Warn("taskade: skip folder the token cannot read", zap.String("folder_id", folder.ID), zap.Int("status", status))
					continue
				}
				return nil, err
			}
			for _, project := range projects.Items {
				if project == nil || project.ID == "" || seen[project.ID] {
					continue
				}
				seen[project.ID] = true
				refs = append(refs, taskadeProjectRef{project: *project, workspace: workspace, folder: *folder})
			}
		}
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].project.ID < refs[j].project.ID })
	return refs, nil
}

func (c *TaskadeConnector) listTasks(ctx context.Context, projectID string) ([]taskadeTask, error) {
	var tasks []taskadeTask
	after := ""
	for {
		query := url.Values{"limit": {strconv.Itoa(taskadeTaskPageSize)}}
		if after != "" {
			query.Set("after", after)
		}
		var page taskadeTaskPage
		if err := c.doJSON(ctx, "projects/"+url.PathEscape(projectID)+"/tasks", query, &page); err != nil {
			return nil, err
		}
		tasks = append(tasks, page.Items...)
		if !page.HasMore || page.NextCursor == nil || *page.NextCursor == "" {
			return tasks, nil
		}
		if *page.NextCursor == after {
			return nil, fmt.Errorf("Taskade task pagination did not advance for project %s", projectID)
		}
		after = *page.NextCursor
	}
}

// taskNote returns the note of a task, or "" when the task has none. The API
// answers 404 for a task without a note.
func (c *TaskadeConnector) taskNote(ctx context.Context, projectID, taskID string) (string, error) {
	var response taskadeNoteResponse
	err := c.doJSON(ctx, "projects/"+url.PathEscape(projectID)+"/tasks/"+url.PathEscape(taskID)+"/note", nil, &response)
	if err != nil {
		if taskadeStatus(err) == http.StatusNotFound {
			return "", nil
		}
		return "", err
	}
	if response.Item == nil {
		return "", nil
	}
	return strings.TrimSpace(response.Item.Value), nil
}

// projectDocument builds the Markdown document of one project. It returns
// false when the project is gone or no longer readable. When its note reads
// need more time than the run has left, it returns errTaskadeOutOfTime, unless
// the project is the first of the run (first): a retry could not do better, so
// that project is synced without its notes.
func (c *TaskadeConnector) projectDocument(ctx context.Context, ref taskadeProjectRef, updatedAt time.Time, first bool) (SourceDocument, bool, error) {
	tasks, err := c.listTasks(ctx, ref.project.ID)
	if err != nil {
		if status := taskadeStatus(err); status == http.StatusForbidden || status == http.StatusNotFound {
			common.Warn("taskade: skip project the token cannot read", zap.String("project_id", ref.project.ID), zap.Int("status", status))
			return SourceDocument{}, false, nil
		}
		return SourceDocument{}, false, err
	}
	notes := map[string]string{}
	readNotes := c.includeNotes
	if deadline, ok := ctx.Deadline(); ok && readNotes {
		if cost := time.Duration(len(tasks)) * c.minInterval; cost > time.Until(deadline) {
			if !first {
				return SourceDocument{}, false, errTaskadeOutOfTime
			}
			common.Warn("taskade: sync a project without its notes, which cannot be read within the task timeout",
				zap.String("project_id", ref.project.ID), zap.Int("tasks", len(tasks)), zap.Duration("needed", cost))
			readNotes = false
		}
	}
	if readNotes {
		for _, task := range tasks {
			note, err := c.taskNote(ctx, ref.project.ID, task.ID)
			if err != nil {
				return SourceDocument{}, false, err
			}
			if note != "" {
				notes[task.ID] = note
			}
		}
	}

	title := strings.TrimSpace(ref.project.Name)
	if title == "" {
		title = "Untitled project " + ref.project.ID
	}
	semanticIdentifier := taskadeSemanticIdentifier(ref, title)
	blob := []byte(taskadeProjectMarkdown(title, tasks, notes))
	return SourceDocument{
		SourceID:           taskadeSourceID(ref.project.ID),
		SemanticIdentifier: semanticIdentifier,
		Extension:          ".md",
		Blob:               blob,
		UpdatedAt:          updatedAt,
		SizeBytes:          int64(len(blob)),
		Metadata: map[string]any{
			"url":            taskadeProjectURLBase + ref.project.ID,
			"project_id":     ref.project.ID,
			"workspace_id":   ref.workspace.ID,
			"workspace_name": ref.workspace.Name,
			"folder_id":      ref.folder.ID,
			"folder_name":    ref.folder.Name,
			"completed":      strconv.FormatBool(ref.project.Completed),
		},
		Fingerprint: stableFingerprint(map[string]any{
			"semantic_identifier": semanticIdentifier,
			"workspace_id":        ref.workspace.ID,
			"folder_id":           ref.folder.ID,
			"completed":           ref.project.Completed,
			"content":             contentFingerprint(blob),
		}),
	}, true, nil
}

func taskadeSourceID(projectID string) string {
	return taskadeSourcePrefix + projectID
}

// taskadeSemanticIdentifier names a project by its place: workspace, folder
// and title. A workspace's home folder has the workspace ID, so it adds no name.
func taskadeSemanticIdentifier(ref taskadeProjectRef, title string) string {
	parts := []string{}
	if name := strings.TrimSpace(ref.workspace.Name); name != "" {
		parts = append(parts, name)
	}
	if name := strings.TrimSpace(ref.folder.Name); name != "" && ref.folder.ID != ref.workspace.ID {
		parts = append(parts, name)
	}
	return strings.Join(append(parts, title), " / ")
}

// taskadeProjectMarkdown renders the task tree as a nested Markdown list, each
// task followed by its note. The API lists the project title as the root task;
// that root is folded into the heading.
func taskadeProjectMarkdown(title string, tasks []taskadeTask, notes map[string]string) string {
	known := make(map[string]bool, len(tasks))
	for _, task := range tasks {
		known[task.ID] = true
	}
	children := map[string][]taskadeTask{}
	var roots []taskadeTask
	for _, task := range tasks {
		if task.ParentID == "" || task.ParentID == task.ID || !known[task.ParentID] {
			roots = append(roots, task)
			continue
		}
		children[task.ParentID] = append(children[task.ParentID], task)
	}

	var builder strings.Builder
	builder.WriteString("# ")
	builder.WriteString(title)
	builder.WriteString("\n")
	visited := map[string]bool{}
	var writeTask func(task taskadeTask, depth int)
	writeTask = func(task taskadeTask, depth int) {
		if visited[task.ID] {
			return
		}
		visited[task.ID] = true
		indent := strings.Repeat("  ", depth)
		marker := "- "
		if task.Completed {
			marker = "- [x] "
		}
		builder.WriteString(indent)
		builder.WriteString(marker)
		builder.WriteString(taskadeIndentLines(strings.TrimSpace(task.Text), indent+"  "))
		builder.WriteString("\n")
		if note := notes[task.ID]; note != "" {
			builder.WriteString("\n")
			builder.WriteString(indent + "  ")
			builder.WriteString(taskadeIndentLines(note, indent+"  "))
			builder.WriteString("\n\n")
		}
		for _, child := range children[task.ID] {
			writeTask(child, depth+1)
		}
	}
	builder.WriteString("\n")
	for _, root := range roots {
		if len(roots) == 1 && strings.TrimSpace(root.Text) == title {
			visited[root.ID] = true
			if note := notes[root.ID]; note != "" {
				builder.WriteString(note)
				builder.WriteString("\n\n")
			}
			for _, child := range children[root.ID] {
				writeTask(child, 0)
			}
			continue
		}
		writeTask(root, 0)
	}
	// A parent cycle leaves tasks unreachable from any root; keep their text.
	for _, task := range tasks {
		writeTask(task, 0)
	}
	return strings.TrimRight(builder.String(), "\n") + "\n"
}

func taskadeIndentLines(text, indent string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\n"+indent)
}

type taskadeSyncSession struct {
	connector      *TaskadeConnector
	request        SyncRequest
	batchSize      int
	projects       []taskadeProjectRef
	projectsLoaded bool
	index          int
	resumeSourceID string
	emitted        bool
}

// NextBatch returns the next batch of project documents. Taskade has no
// updated-since filter, so every window lists all projects.
func (s *taskadeSyncSession) NextBatch(ctx context.Context) (SyncBatch, error) {
	if !s.projectsLoaded {
		projects, err := s.connector.listProjects(ctx)
		if err != nil {
			return SyncBatch{}, err
		}
		s.projects = projects
		s.projectsLoaded = true
		if s.resumeSourceID != "" {
			found := false
			for index, ref := range projects {
				if taskadeSourceID(ref.project.ID) == s.resumeSourceID {
					s.index = index + 1
					found = true
					break
				}
			}
			if !found {
				return SyncBatch{}, fmt.Errorf("Taskade resume project %q was not found in the current listing: %w", s.resumeSourceID, ErrSyncResumeInvalid)
			}
		}
	}

	updatedAt := s.request.WindowEnd
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	documents := make([]SourceDocument, 0, s.batchSize)
	for len(documents) < s.batchSize && s.index < len(s.projects) {
		document, ok, err := s.connector.projectDocument(ctx, s.projects[s.index], updatedAt, !s.emitted && len(documents) == 0)
		if errors.Is(err, errTaskadeOutOfTime) && len(documents) > 0 {
			break // commit what is done; the next call stops before this project
		}
		if err != nil {
			return SyncBatch{}, err
		}
		s.index++
		if ok {
			documents = append(documents, document)
		}
	}
	if len(documents) == 0 {
		return SyncBatch{}, io.EOF
	}
	s.emitted = true
	last := documents[len(documents)-1].SourceID
	return SyncBatch{Documents: documents, Checkpoint: &SyncCheckpoint{Cursor: last, SourceID: last, UpdatedAt: &updatedAt}}, nil
}

func (s *taskadeSyncSession) Close() error { return nil }

type taskadePruneSession struct {
	documents []SlimDocument
	batchSize int
	index     int
}

func (s *taskadePruneSession) NextBatch(ctx context.Context) (PruneBatch, error) {
	if s.index >= len(s.documents) {
		return PruneBatch{}, io.EOF
	}
	end := min(s.index+s.batchSize, len(s.documents))
	documents := s.documents[s.index:end]
	s.index = end
	return PruneBatch{Documents: documents}, nil
}

func (s *taskadePruneSession) Close() error { return nil }
