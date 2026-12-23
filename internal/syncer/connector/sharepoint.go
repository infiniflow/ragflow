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

package connector

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// SharePoint connector constants.
const (
	sharepointGraphBase           = "https://graph.microsoft.com/v1.0"
	sharepointTokenURLFormat      = "https://login.microsoftonline.com/%s/oauth2/v2.0/token"
	sharepointGraphScope          = "https://graph.microsoft.com/.default"
	sharepointDefaultBatchSize    = 2
	sharepointRequestTimeout      = 60 * time.Second
	sharepointRetryCount          = 4
	sharepointRetryBaseDelay      = 200 * time.Millisecond
	sharepointTokenExpiryMargin   = 5 * time.Minute
	sharepointMaxJSONResponseSize = 16 * 1024 * 1024
	sharepointDefaultMaxFileSize  = 256 * 1024 * 1024
)

// sharepointMaxFileSize caps downloaded file content. Package variable so
// tests can shrink it.
var sharepointMaxFileSize int64 = sharepointDefaultMaxFileSize

// SharePointConnector reads files from SharePoint document libraries through
// the Microsoft Graph API using an app-only (client-credentials) token.
type SharePointConnector struct {
	tenantID     string
	clientID     string
	clientSecret string
	siteURL      string
	batchSize    int

	folderPaths       []string
	includeSubfolders bool

	clientMu    sync.Mutex
	accessToken string
	tokenExpiry time.Time
	httpClient  *http.Client
	now         func() time.Time

	tokenURL     string
	graphBaseURL string
}

// NewSharePointConnector creates a SharePoint connector from connector config.
func NewSharePointConnector(config map[string]any) (*SharePointConnector, error) {
	credentials := configAnyMap(config["credentials"])
	folderPaths, err := parseSharePointFolderPaths(config["folder_paths"])
	if err != nil {
		return nil, err
	}

	batchSize := configInt(firstNonEmpty(stringConfig(config["sync_batch_size"]), stringConfig(config["batch_size"])), sharepointDefaultBatchSize)
	if batchSize <= 0 {
		batchSize = sharepointDefaultBatchSize
	}

	return &SharePointConnector{
		tenantID:     strings.TrimSpace(stringConfig(credentials["tenant_id"])),
		clientID:     strings.TrimSpace(stringConfig(credentials["client_id"])),
		clientSecret: stringConfig(credentials["client_secret"]),
		siteURL:      strings.TrimSpace(stringConfig(credentials["site_url"])),
		batchSize:    batchSize,
		httpClient:   &http.Client{Timeout: sharepointRequestTimeout},
		tokenURL:     "",
		graphBaseURL: sharepointGraphBase,

		folderPaths:       folderPaths,
		includeSubfolders: len(folderPaths) == 0 || configBoolDefault(config["include_subfolders"], true),
	}, nil
}

// Validate validates SharePoint connector settings, credentials, and access.
func (c *SharePointConnector) Validate(ctx context.Context) error {
	_, _, err := c.loadScopes(ctx, true)
	if err == nil {
		return nil
	}
	var validation *ConnectorValidationError
	var credentials *ConnectorMissingCredentialError
	if errors.As(err, &validation) || errors.As(err, &credentials) {
		return err
	}
	return c.siteValidationError(err)
}

// ValidateConnectorSetting validates SharePoint settings from an unsaved config.
func (c *SharePointConnector) ValidateConnectorSetting(ctx context.Context, request map[string]any) error {
	ctx, cancel := context.WithTimeout(ctx, connectorSettingValidationTimeout)
	defer cancel()
	return c.Validate(ctx)
}

func (c *SharePointConnector) loadScopes(ctx context.Context, validating bool) (*sharePointSite, []sharePointDriveScope, error) {
	if c == nil {
		return nil, nil, &ConnectorValidationError{Message: "SharePoint connector is nil"}
	}
	if c.tenantID == "" || c.clientID == "" || c.clientSecret == "" || c.siteURL == "" {
		return nil, nil, &ConnectorMissingCredentialError{Message: "SharePoint credentials are incomplete: tenant_id, client_id, client_secret, and site_url are required"}
	}
	if c.batchSize <= 0 {
		return nil, nil, &ConnectorValidationError{Message: "SharePoint connector batch_size must be a positive integer"}
	}
	if _, err := c.token(ctx); err != nil {
		return nil, nil, &ConnectorMissingCredentialError{Message: fmt.Sprintf("Failed to acquire SharePoint access token: %v", err)}
	}
	site, err := c.resolveSite(ctx)
	if err != nil {
		return nil, nil, err
	}
	if validating && len(c.folderPaths) == 0 {
		return site, nil, nil
	}
	drives, err := c.listDrives(ctx, site.ID)
	if err != nil {
		return nil, nil, err
	}
	scopes, err := c.resolveDriveScopes(ctx, drives)
	return site, scopes, err
}

// OpenSync opens one SharePoint sync session.
func (c *SharePointConnector) OpenSync(ctx context.Context, request SyncRequest) (SyncSession, error) {
	site, scopes, err := c.loadScopes(ctx, false)
	if err != nil {
		return nil, err
	}
	key := sharePointPollScope(site.ID, scopes, c.includeSubfolders)
	// Only a successful scan of this selection establishes a lower bound.
	if request.PollScope != key {
		request.WindowStart = nil
		request.FromBeginning = true
	}
	session := &sharePointSyncSession{
		pollScope: key,
		connector: c,
		request:   request,
		site:      site,
		scopes:    scopes,
		batchSize: c.batchSize,
	}
	if err := session.applyResume(request.Resume); err != nil {
		return nil, err
	}
	return session, nil
}

// OpenPrune opens one complete SharePoint prune snapshot session.
func (c *SharePointConnector) OpenPrune(ctx context.Context, request PruneRequest) (PruneSession, error) {
	_, scopes, err := c.loadScopes(ctx, false)
	if err != nil {
		return nil, err
	}
	var documents []SlimDocument
	for _, scope := range scopes {
		files, err := c.walkDriveFiles(ctx, scope.drive.ID, scope.folderIDs)
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			documents = append(documents, SlimDocument{SourceID: sharePointDocID(scope.drive.ID, file.ID)})
		}
	}
	return &sharePointPruneSession{documents: documents, batchSize: c.batchSize}, nil
}

// ---------------------------------------------------------------------------
// Microsoft Graph client
// ---------------------------------------------------------------------------

type sharePointSite struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	WebURL string `json:"webUrl"`
}

type sharePointDrive struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	DriveType string `json:"driveType"`
	WebURL    string `json:"webUrl"`
}

type sharePointDriveScope struct {
	drive     sharePointDrive
	folderIDs []string
}

type sharePointItem struct {
	ID                   string                 `json:"id"`
	Name                 string                 `json:"name"`
	Size                 int64                  `json:"size"`
	WebURL               string                 `json:"webUrl"`
	LastModifiedDateTime string                 `json:"lastModifiedDateTime"`
	Folder               *sharePointFolderFacet `json:"folder,omitempty"`
	File                 *sharePointFileFacet   `json:"file,omitempty"`
}

type sharePointFolderFacet struct {
	ChildCount int `json:"childCount"`
}

type sharePointFileFacet struct {
	MimeType string `json:"mimeType"`
}

type sharePointDrivesPage struct {
	NextLink string            `json:"@odata.nextLink"`
	Value    []sharePointDrive `json:"value"`
}

type sharePointChildrenPage struct {
	NextLink string           `json:"@odata.nextLink"`
	Value    []sharePointItem `json:"value"`
}

type sharePointTokenResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
}

type sharePointCachedToken struct {
	accessToken string
	expiresAt   time.Time
}

type sharePointGraphErrorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// sharePointAPIError marks a non-2xx Microsoft Graph response.
type sharePointAPIError struct {
	status int
	body   string
}

func (e *sharePointAPIError) Error() string {
	return fmt.Sprintf("SharePoint Graph API request failed with status %d: %s", e.status, e.body)
}

// siteAPIPath converts a site URL such as
// https://contoso.sharepoint.com/sites/MySite into the Graph relative path
// /sites/contoso.sharepoint.com:/sites/MySite.
func (c *SharePointConnector) siteAPIPath() string {
	parsed, err := url.Parse(c.siteURL)
	if err != nil || parsed.Host == "" {
		return ""
	}
	pathPart := strings.Trim(parsed.Path, "/")
	if pathPart == "" {
		return "/sites/" + parsed.Host
	}
	segments := strings.Split(pathPart, "/")
	escaped := make([]string, len(segments))
	for i, segment := range segments {
		escaped[i] = url.PathEscape(segment)
	}
	return "/sites/" + parsed.Host + ":/" + strings.Join(escaped, "/")
}

// resolveSite resolves the configured site URL through the Graph API.
func (c *SharePointConnector) resolveSite(ctx context.Context) (*sharePointSite, error) {
	apiPath := c.siteAPIPath()
	if apiPath == "" {
		return nil, &ConnectorValidationError{Message: fmt.Sprintf("Invalid SharePoint site URL %q", c.siteURL)}
	}
	var site sharePointSite
	if err := c.getJSON(ctx, c.graphBaseURL+apiPath, &site); err != nil {
		return nil, err
	}
	if site.ID == "" {
		return nil, &ConnectorValidationError{Message: "Failed to access SharePoint site"}
	}
	return &site, nil
}

// listDrives lists every document library under the site, following
// @odata.nextLink pagination.
func (c *SharePointConnector) listDrives(ctx context.Context, siteID string) ([]sharePointDrive, error) {
	var drives []sharePointDrive
	apiURL := c.graphBaseURL + "/sites/" + url.PathEscape(siteID) + "/drives"
	for apiURL != "" {
		var page sharePointDrivesPage
		if err := c.getJSON(ctx, apiURL, &page); err != nil {
			return nil, err
		}
		drives = append(drives, page.Value...)
		apiURL = page.NextLink
	}
	return drives, nil
}

// listChildren lists the children of a drive item; an empty itemID refers to
// the drive root.
func (c *SharePointConnector) listChildren(ctx context.Context, driveID, itemID string) ([]sharePointItem, error) {
	var items []sharePointItem
	var apiURL string
	if itemID == "" {
		apiURL = c.graphBaseURL + "/drives/" + url.PathEscape(driveID) + "/root/children"
	} else {
		apiURL = c.graphBaseURL + "/drives/" + url.PathEscape(driveID) + "/items/" + url.PathEscape(itemID) + "/children"
	}
	for apiURL != "" {
		var page sharePointChildrenPage
		if err := c.getJSON(ctx, apiURL, &page); err != nil {
			return nil, err
		}
		items = append(items, page.Value...)
		apiURL = page.NextLink
	}
	return items, nil
}

// parseSharePointFolderPaths normalizes optional folder_paths arrays and
// rejects dot segments, root-only values, or non-array inputs.
func parseSharePointFolderPaths(raw any) ([]string, error) {
	var entries []string
	switch typed := raw.(type) {
	case nil:
		return nil, nil
	case []string:
		entries = typed
	case []any:
		for _, item := range typed {
			if item == nil {
				continue
			}
			s, ok := item.(string)
			if !ok {
				return nil, &ConnectorValidationError{Message: "SharePoint folder_paths entries must be strings"}
			}
			entries = append(entries, s)
		}
	default:
		return nil, &ConnectorValidationError{Message: "SharePoint folder_paths must be a list of folder paths"}
	}
	seen, paths := make(map[string]struct{}, len(entries)), make([]string, 0, len(entries))
	for _, entry := range entries {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		var segments []string
		for _, seg := range strings.Split(trimmed, "/") {
			if seg == "." || seg == ".." {
				return nil, &ConnectorValidationError{Message: fmt.Sprintf("SharePoint folder path %q must not contain '.' or '..' segments", entry)}
			}
			if seg != "" {
				segments = append(segments, seg)
			}
		}
		if len(segments) == 0 {
			return nil, &ConnectorValidationError{Message: fmt.Sprintf("SharePoint folder path %q must specify a folder", entry)}
		}
		norm := "/" + strings.Join(segments, "/")
		key := strings.ToLower(norm)
		if _, dup := seen[key]; !dup {
			seen[key] = struct{}{}
			paths = append(paths, norm)
		}
	}
	return paths, nil
}

func sharePointDriveMatchesSegment(drive sharePointDrive, segment string) bool {
	if strings.EqualFold(strings.TrimSpace(drive.Name), segment) {
		return true
	}
	if parsed, err := url.Parse(strings.TrimSpace(drive.WebURL)); err == nil {
		slug := strings.Trim(parsed.Path, "/")
		if idx := strings.LastIndex(slug, "/"); idx >= 0 {
			slug = slug[idx+1:]
		}
		return slug != "" && strings.EqualFold(slug, segment)
	}
	return false
}

func (c *SharePointConnector) resolveFolderItem(ctx context.Context, driveID string, segments []string) (*sharePointItem, bool, error) {
	escaped := make([]string, len(segments))
	for i, seg := range segments {
		escaped[i] = url.PathEscape(seg)
	}
	var item sharePointItem
	if err := c.getJSON(ctx, c.graphBaseURL+"/drives/"+url.PathEscape(driveID)+"/root:/"+strings.Join(escaped, "/"), &item); err != nil {
		var apiErr *sharePointAPIError
		if errors.As(err, &apiErr) && apiErr.status == http.StatusNotFound {
			return nil, false, nil
		}
		return nil, false, err
	}
	return &item, true, nil
}

// PollScope binds both the completed window and partial drive progress to
// Graph IDs. Different library aliases can resolve to the same selection.
func (s *sharePointSyncSession) PollScope() string { return s.pollScope }

func sharePointPollScope(siteID string, scopes []sharePointDriveScope, recursive bool) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%t\x00", siteID, recursive)
	for _, scope := range scopes {
		for _, id := range scope.folderIDs {
			fmt.Fprintf(h, "%s\x00%s\x00", scope.drive.ID, id)
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// resolveDriveScopes maps configured folder_paths onto deterministic, ID-sorted
// document library scopes. Empty folder_paths selects every drive root.
func (c *SharePointConnector) resolveDriveScopes(ctx context.Context, drives []sharePointDrive) ([]sharePointDriveScope, error) {
	sorted := append([]sharePointDrive(nil), drives...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	if len(c.folderPaths) == 0 {
		scopes := make([]sharePointDriveScope, len(sorted))
		for i, drive := range sorted {
			scopes[i] = sharePointDriveScope{drive: drive, folderIDs: []string{""}}
		}
		return scopes, nil
	}
	foldersByDrive := make(map[string]map[string]string)
	addTarget := func(driveID, path, folderID string) {
		if foldersByDrive[driveID] == nil {
			foldersByDrive[driveID] = make(map[string]string)
		}
		foldersByDrive[driveID][strings.ToLower(path)] = folderID
	}
	for _, folderPath := range c.folderPaths {
		segments := strings.Split(strings.TrimPrefix(folderPath, "/"), "/")
		var candidates []sharePointDrive
		for _, drive := range sorted {
			if sharePointDriveMatchesSegment(drive, segments[0]) {
				candidates = append(candidates, drive)
			}
		}
		rel, unprefixed := segments[1:], false
		if len(candidates) == 0 {
			candidates, rel, unprefixed = sorted, segments, true
		} else if len(rel) == 0 {
			if len(candidates) > 1 {
				return nil, &ConnectorValidationError{Message: fmt.Sprintf("SharePoint folder %q matches multiple document libraries", folderPath)}
			}
			addTarget(candidates[0].ID, "", "")
			continue
		}
		var matchedDrive sharePointDrive
		var matchedItem *sharePointItem
		matches := 0
		for _, drive := range candidates {
			item, found, err := c.resolveFolderItem(ctx, drive.ID, rel)
			if err != nil {
				return nil, err
			}
			if !found {
				continue
			}
			matches++
			if matches > 1 {
				msg := fmt.Sprintf("SharePoint folder %q matches multiple document libraries", folderPath)
				if unprefixed {
					msg += "; prefix it with the library name"
				}
				return nil, &ConnectorValidationError{Message: msg}
			}
			matchedDrive, matchedItem = drive, item
		}
		if matches == 0 {
			return nil, &ConnectorValidationError{Message: fmt.Sprintf("SharePoint folder %q was not found", folderPath)}
		}
		if matchedItem.Folder == nil || matchedItem.ID == "" {
			return nil, &ConnectorValidationError{Message: fmt.Sprintf("SharePoint path %q is not a folder", folderPath)}
		}
		addTarget(matchedDrive.ID, strings.Join(rel, "/"), matchedItem.ID)
	}
	scopes := make([]sharePointDriveScope, 0, len(foldersByDrive))
	for _, drive := range sorted {
		if paths, ok := foldersByDrive[drive.ID]; ok {
			// Drop descendants only after every configured path has been validated.
			var folderIDs []string
			for path, id := range paths {
				covered := false
				for c.includeSubfolders && path != "" {
					parent := strings.LastIndexByte(path, '/')
					path = path[:max(0, parent)]
					if _, covered = paths[path]; covered {
						break
					}
				}
				if !covered {
					folderIDs = append(folderIDs, id)
				}
			}
			sort.Strings(folderIDs)
			scopes = append(scopes, sharePointDriveScope{drive: drive, folderIDs: folderIDs})
		}
	}
	return scopes, nil
}

// walkDriveFiles depth-first walks the starting folders of a drive, recursing
// into subfolders only when includeSubfolders is true, and deduplicating files.
func (c *SharePointConnector) walkDriveFiles(ctx context.Context, driveID string, startFolderIDs []string) ([]sharePointItem, error) {
	if len(startFolderIDs) == 0 {
		startFolderIDs = []string{""}
	}
	var files []sharePointItem
	stack := make([]string, len(startFolderIDs))
	for i, id := range startFolderIDs {
		stack[len(startFolderIDs)-1-i] = id
	}
	seenFolders, seenFiles := make(map[string]struct{}, len(startFolderIDs)), make(map[string]struct{})
	for len(stack) > 0 {
		folderID := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if _, visited := seenFolders[folderID]; visited {
			continue
		}
		seenFolders[folderID] = struct{}{}
		children, err := c.listChildren(ctx, driveID, folderID)
		if err != nil {
			return nil, err
		}
		for _, child := range children {
			if child.Folder != nil {
				if c.includeSubfolders && child.ID != "" {
					stack = append(stack, child.ID)
				}
			} else if child.ID == "" {
				files = append(files, child)
			} else if _, dup := seenFiles[child.ID]; !dup {
				seenFiles[child.ID] = struct{}{}
				files = append(files, child)
			}
		}
	}
	return files, nil
}

// downloadContent downloads a file's raw bytes.
func (c *SharePointConnector) downloadContent(ctx context.Context, driveID, itemID string) ([]byte, error) {
	apiURL := c.graphBaseURL + "/drives/" + url.PathEscape(driveID) + "/items/" + url.PathEscape(itemID) + "/content"
	return c.getBytes(ctx, apiURL)
}

// getJSON fetches and decodes one Graph JSON response.
func (c *SharePointConnector) getJSON(ctx context.Context, apiURL string, out any) error {
	body, err := c.doGraphRequest(ctx, apiURL, sharepointMaxJSONResponseSize)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

// getBytes fetches a raw Graph response body (file content).
func (c *SharePointConnector) getBytes(ctx context.Context, apiURL string) ([]byte, error) {
	return c.doGraphRequest(ctx, apiURL, sharepointMaxFileSize)
}

// doGraphRequest issues one authorized Graph GET, retrying transient failures
// and refreshing an expired access token once on 401.
func (c *SharePointConnector) doGraphRequest(ctx context.Context, apiURL string, maxBody int64) ([]byte, error) {
	token, err := c.token(ctx)
	if err != nil {
		return nil, err
	}

	var lastErr error
	retriedUnauthorized := false
	for attempt := 1; attempt <= sharepointRetryCount; attempt++ {
		requestCtx, cancel := context.WithTimeout(ctx, sharepointRequestTimeout)
		req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, apiURL, nil)
		if err != nil {
			cancel()
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := c.httpClient.Do(req)
		if err != nil {
			cancel()
			lastErr = err
		} else {
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
			resp.Body.Close()
			cancel()
			if resp.StatusCode >= 400 {
				lastErr = sharePointGraphError(resp.StatusCode, body)
				if resp.StatusCode == http.StatusUnauthorized && !retriedUnauthorized {
					c.invalidateToken(token)
					token, err = c.token(ctx)
					if err != nil {
						return nil, err
					}
					retriedUnauthorized = true
					attempt--
					continue
				}
				if !sharePointRetryable(resp.StatusCode) {
					return nil, lastErr
				}
			} else if readErr != nil {
				return nil, readErr
			} else if int64(len(body)) > maxBody {
				return nil, fmt.Errorf("SharePoint API response from %s exceeds maximum size of %d bytes", apiURL, maxBody)
			} else {
				return body, nil
			}
		}
		if attempt == sharepointRetryCount {
			break
		}
		delay := time.Duration(attempt) * sharepointRetryBaseDelay
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
	return nil, lastErr
}

func sharePointGraphError(status int, body []byte) error {
	message := strings.TrimSpace(string(body))
	var parsed sharePointGraphErrorBody
	if json.Unmarshal(body, &parsed) == nil && parsed.Error.Message != "" {
		message = parsed.Error.Message
	}
	return &sharePointAPIError{status: status, body: message}
}

func sharePointRetryable(status int) bool {
	switch status {
	case http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	}
	return false
}

// token returns a cached or freshly acquired app-only access token.
func (c *SharePointConnector) token(ctx context.Context) (string, error) {
	c.clientMu.Lock()
	if c.accessToken != "" && !c.cachedTokenExpiredLocked() {
		token := c.accessToken
		c.clientMu.Unlock()
		return token, nil
	}
	c.clientMu.Unlock()

	cached, err := c.requestAccessToken(ctx)
	if err != nil {
		return "", err
	}
	if cached.accessToken == "" {
		return "", &ConnectorMissingCredentialError{Message: "SharePoint token endpoint returned an empty access token"}
	}

	c.clientMu.Lock()
	c.accessToken = cached.accessToken
	c.tokenExpiry = cached.expiresAt
	c.clientMu.Unlock()
	return cached.accessToken, nil
}

func (c *SharePointConnector) cachedTokenExpiredLocked() bool {
	return c.tokenExpiry.IsZero() || !c.currentTime().Add(sharepointTokenExpiryMargin).Before(c.tokenExpiry)
}

func (c *SharePointConnector) invalidateToken(token string) {
	c.clientMu.Lock()
	defer c.clientMu.Unlock()
	if c.accessToken == token {
		c.accessToken = ""
		c.tokenExpiry = time.Time{}
	}
}

func (c *SharePointConnector) currentTime() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *SharePointConnector) requestAccessToken(ctx context.Context) (sharePointCachedToken, error) {
	tokenURL := c.tokenURL
	if tokenURL == "" {
		tokenURL = fmt.Sprintf(sharepointTokenURLFormat, url.PathEscape(c.tenantID))
	}
	form := url.Values{
		"client_id":     {c.clientID},
		"client_secret": {c.clientSecret},
		"grant_type":    {"client_credentials"},
		"scope":         {sharepointGraphScope},
	}
	requestCtx, cancel := context.WithTimeout(ctx, sharepointRequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return sharePointCachedToken{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return sharePointCachedToken{}, err
	}
	defer resp.Body.Close()
	const maxTokenResponseSize = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenResponseSize+1))
	if err != nil {
		return sharePointCachedToken{}, err
	}
	if len(body) > maxTokenResponseSize {
		return sharePointCachedToken{}, fmt.Errorf("SharePoint token response exceeds maximum size of %d bytes", maxTokenResponseSize)
	}
	if resp.StatusCode >= 400 {
		message := strings.TrimSpace(string(body))
		var parsed sharePointGraphErrorBody
		if json.Unmarshal(body, &parsed) == nil && parsed.Error.Message != "" {
			message = parsed.Error.Message
		}
		return sharePointCachedToken{}, &ConnectorMissingCredentialError{Message: fmt.Sprintf("Failed to acquire SharePoint access token: %s", message)}
	}
	var token sharePointTokenResponse
	if err := json.Unmarshal(body, &token); err != nil {
		return sharePointCachedToken{}, err
	}
	if token.ExpiresIn <= 0 {
		return sharePointCachedToken{}, fmt.Errorf("SharePoint token endpoint returned invalid expires_in")
	}
	return sharePointCachedToken{
		accessToken: token.AccessToken,
		expiresAt:   c.currentTime().Add(time.Duration(token.ExpiresIn) * time.Second),
	}, nil
}

// siteValidationError maps Graph failures during settings validation.
func (c *SharePointConnector) siteValidationError(err error) error {
	var apiErr *sharePointAPIError
	if errors.As(err, &apiErr) {
		if apiErr.status == http.StatusUnauthorized || apiErr.status == http.StatusForbidden {
			return &ConnectorValidationError{Message: "Invalid credentials or insufficient permissions for SharePoint"}
		}
	}
	return &ConnectorValidationError{Message: fmt.Sprintf("SharePoint validation error: %v", err)}
}

// ---------------------------------------------------------------------------
// Document building
// ---------------------------------------------------------------------------

// sharePointDocID namespaces a Graph driveItem ID by its drive ID because
// driveItem IDs are only unique within a single drive.
func sharePointDocID(driveID, itemID string) string {
	return driveID + ":" + itemID
}

// sharePointExtension derives the file extension (with leading dot) from a
// file name, mirroring the connector's document shape.
func sharePointExtension(name string) string {
	if index := strings.LastIndex(name, "."); index >= 0 && index < len(name)-1 {
		return name[index:]
	}
	return ""
}

func (s *sharePointSyncSession) fileToDocument(ctx context.Context, drive sharePointDrive, file sharePointItem) (*SourceDocument, error) {
	name := file.Name
	if name == "" {
		name = file.ID
	}
	blob, err := s.connector.downloadContent(ctx, drive.ID, file.ID)
	if err != nil {
		return nil, err
	}

	sizeBytes := file.Size
	if sizeBytes <= 0 {
		sizeBytes = int64(len(blob))
	}

	modified := parseOutlookTime(file.LastModifiedDateTime)
	if modified.IsZero() {
		modified = time.Now().UTC()
	}

	metadata := map[string]any{
		"drive":         drive.Name,
		"drive_id":      drive.ID,
		"drive_item_id": file.ID,
	}
	if file.WebURL != "" {
		metadata["web_url"] = file.WebURL
	}

	return &SourceDocument{
		SourceID:           sharePointDocID(drive.ID, file.ID),
		SemanticIdentifier: name,
		Extension:          sharePointExtension(name),
		Blob:               blob,
		UpdatedAt:          modified,
		SizeBytes:          sizeBytes,
		Metadata:           metadata,
	}, nil
}

// ---------------------------------------------------------------------------
// Sync session with checkpoint resume
// ---------------------------------------------------------------------------

type sharePointSyncSession struct {
	connector *SharePointConnector
	request   SyncRequest
	site      *sharePointSite
	scopes    []sharePointDriveScope
	batchSize int

	pollScope          string
	resumeAfterDriveID string
	driveIndex         int
	pending            []SourceDocument
	pendingCheckpoint  *SyncCheckpoint
	done               bool
}

// NextBatch returns the next SharePoint document batch.
func (s *sharePointSyncSession) NextBatch(ctx context.Context) (SyncBatch, error) {
	for {
		if s.done {
			return SyncBatch{}, io.EOF
		}
		if len(s.pending) == 0 {
			if s.driveIndex >= len(s.scopes) {
				s.done = true
				return SyncBatch{}, io.EOF
			}
			scope := s.scopes[s.driveIndex]
			s.driveIndex++
			if scope.drive.ID <= s.resumeAfterDriveID {
				continue
			}
			documents, err := s.driveDocuments(ctx, scope)
			if err != nil {
				return SyncBatch{}, err
			}
			if len(documents) == 0 {
				continue
			}
			s.pending = documents
			updatedAt := s.maxUpdatedAt(documents)
			checkpoint := &SyncCheckpoint{
				Cursor:    s.pollScope,
				SourceID:  fmt.Sprintf("sharepoint_drive_%s", scope.drive.ID),
				UpdatedAt: &updatedAt,
			}
			// The checkpoint only advances once the whole drive is flushed so
			// an interrupted run re-processes a partially committed drive.
			s.pendingCheckpoint = checkpoint
		}
		n := s.batchSize
		if n > len(s.pending) {
			n = len(s.pending)
		}
		chunk := s.pending[:n]
		s.pending = s.pending[n:]
		var checkpoint *SyncCheckpoint
		if len(s.pending) == 0 && s.pendingCheckpoint != nil {
			checkpoint = s.pendingCheckpoint
			s.pendingCheckpoint = nil
		}
		return SyncBatch{Documents: chunk, Checkpoint: checkpoint}, nil
	}
}

// Close closes the SharePoint sync session.
func (s *sharePointSyncSession) Close() error {
	return nil
}

func (s *sharePointSyncSession) applyResume(checkpoint *SyncCheckpoint) error {
	if checkpoint == nil {
		return nil
	}
	if checkpoint.Cursor != s.pollScope {
		return fmt.Errorf("sharepoint folder scope changed: %w", ErrSyncResumeInvalid)
	}
	sourceID := checkpoint.SourceID
	const prefix = "sharepoint_drive_"
	if sourceID == "" || !strings.HasPrefix(sourceID, prefix) {
		return fmt.Errorf("sharepoint sync checkpoint has no source anchor: %w", ErrSyncResumeInvalid)
	}
	driveID := strings.TrimPrefix(sourceID, prefix)
	if driveID == "" {
		return fmt.Errorf("sharepoint sync checkpoint has no source anchor: %w", ErrSyncResumeInvalid)
	}
	for _, scope := range s.scopes {
		if scope.drive.ID == driveID {
			s.resumeAfterDriveID = driveID
			return nil
		}
	}
	return fmt.Errorf("sharepoint resume drive %q was not found in the current listing: %w", driveID, ErrSyncResumeInvalid)
}

func (s *sharePointSyncSession) maxUpdatedAt(documents []SourceDocument) time.Time {
	var max time.Time
	for _, document := range documents {
		if document.UpdatedAt.After(max) {
			max = document.UpdatedAt
		}
	}
	return max
}

// driveDocuments builds the documents for one scoped drive, filtering files by
// the sync window before downloading content.
func (s *sharePointSyncSession) driveDocuments(ctx context.Context, scope sharePointDriveScope) ([]SourceDocument, error) {
	files, err := s.connector.walkDriveFiles(ctx, scope.drive.ID, scope.folderIDs)
	if err != nil {
		return nil, err
	}
	var documents []SourceDocument
	for _, file := range files {
		if !s.fileInWindow(scope.drive.ID, file) {
			continue
		}
		doc, err := s.fileToDocument(ctx, scope.drive, file)
		if err != nil {
			return nil, err
		}
		if doc != nil {
			documents = append(documents, *doc)
		}
	}
	return documents, nil
}

// A narrower prune can remove a file without changing the last successful
// polling boundary. Restore missing files even when their timestamp is old.
func (s *sharePointSyncSession) fileInWindow(driveID string, file sharePointItem) bool {
	modified := parseOutlookTime(file.LastModifiedDateTime)
	if modified.IsZero() {
		return true
	}
	if !s.request.WindowEnd.IsZero() && modified.After(s.request.WindowEnd) {
		return false
	}
	if s.request.WindowStart != nil && !modified.After(*s.request.WindowStart) {
		return s.request.HasDocument != nil && !s.request.HasDocument(sharePointDocID(driveID, file.ID))
	}
	return true
}

// ---------------------------------------------------------------------------
// Prune session
// ---------------------------------------------------------------------------

type sharePointPruneSession struct {
	documents []SlimDocument
	batchSize int
	offset    int
}

// NextBatch returns the next slim SharePoint snapshot batch.
func (s *sharePointPruneSession) NextBatch(ctx context.Context) (PruneBatch, error) {
	if s.offset >= len(s.documents) {
		return PruneBatch{}, io.EOF
	}
	n := s.batchSize
	if n <= 0 || n > len(s.documents)-s.offset {
		n = len(s.documents) - s.offset
	}
	batch := s.documents[s.offset : s.offset+n]
	s.offset += n
	return PruneBatch{Documents: batch}, nil
}

// Close closes the SharePoint prune session.
func (s *sharePointPruneSession) Close() error {
	return nil
}
