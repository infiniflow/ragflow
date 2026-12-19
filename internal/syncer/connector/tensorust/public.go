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

// Package tensorust reads bounded, public, credential-free observations.
package tensorust

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	jobs     = "linkedin-jobs"
	posts    = "instagram-posts"
	origin   = "https://tools.tensorust.com"
	maxBytes = 2 << 20
)

type Source struct {
	Product, Query, Location string
	BrowserLink              bool
}

type Record struct {
	ID, Name, Text, Link, Comparison string
}

var (
	username = regexp.MustCompile("^[A-Za-z0-9._]{1,30}$")
	jobID    = regexp.MustCompile("^[0-9]{5,18}$")
	postURL  = regexp.MustCompile("^https://www[.]instagram[.]com/p/([A-Za-z0-9_-]{5,32})/$")
)

func (s Source) Validate() error {
	switch s.Product {
	case jobs:
		for _, value := range []string{s.Query, s.Location} {
			if strings.TrimSpace(value) == "" || utf8.RuneCountInString(value) > 100 || strings.IndexFunc(value, unicode.IsControl) >= 0 {
				return fmt.Errorf("Tensorust requires job keywords and market of up to 100 characters each")
			}
		}
	case posts:
		handle := strings.TrimPrefix(s.Query, "@")
		if !username.MatchString(handle) || strings.Trim(handle, ".") != handle || strings.Contains(handle, "..") {
			return fmt.Errorf("Tensorust requires one public Instagram username without a URL")
		}
	default:
		return fmt.Errorf("unknown Tensorust source")
	}
	return nil
}

func (s Source) Read(ctx context.Context) ([]Record, error) {
	client := &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return s.read(ctx, client)
}

func (s Source) read(ctx context.Context, client *http.Client) ([]Record, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	fields := url.Values{}
	var payload map[string]any
	if s.Product == jobs {
		fields.Set("keywords", s.Query)
		fields.Set("location", s.Location)
		payload = map[string]any{"source": "public", "paid": false, "queries": []map[string]string{{"keywords": s.Query, "location": s.Location}}}
	} else {
		fields.Set("target", s.Query)
		payload = map[string]any{"premium": false, "targets": []string{s.Query}}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/api/"+s.Product+"?channel=ragflow", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Tensorust lookup: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Tensorust lookup returned HTTP %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxBytes {
		return nil, fmt.Errorf("Tensorust response too large")
	}
	var items []Record
	if s.Product == jobs {
		items, err = readJobs(body)
	} else {
		items, err = readPosts(body)
	}
	if err != nil {
		return nil, err
	}
	if s.BrowserLink {
		for i := range items {
			items[i].Comparison = origin + "/" + s.Product + "?channel=ragflow#" + fields.Encode()
		}
	}
	return items, nil
}

func readJobs(body []byte) ([]Record, error) {
	var data struct {
		Jobs     []struct{ JobID, Title, CompanyName, Location, PostedDate, Salary string }
		Warnings []string
	}
	if json.Unmarshal(body, &data) != nil || data.Jobs == nil || data.Warnings == nil || len(data.Jobs) > 10 {
		return nil, fmt.Errorf("invalid Tensorust jobs response")
	}
	if len(data.Warnings) > 0 {
		return nil, fmt.Errorf("Tensorust job sample unavailable or incomplete")
	}
	var items []Record
	for _, job := range data.Jobs {
		if !jobID.MatchString(job.JobID) || strings.TrimSpace(job.Title) == "" {
			return nil, fmt.Errorf("invalid Tensorust listing")
		}
		link := "https://www.linkedin.com/jobs/view/" + job.JobID + "/"
		text := strings.Join([]string{job.Title, job.CompanyName, job.Location, job.PostedDate, job.Salary, link}, "\n")
		items = append(items, Record{ID: "job:" + job.JobID, Name: job.Title + " - " + job.JobID, Text: text, Link: link})
	}
	return items, nil
}

func readPosts(body []byte) ([]Record, error) {
	var data struct {
		Groups []struct {
			Profile, Status string
			Posts           []struct {
				URL, Date       string
				Likes, Comments *int64
			}
		}
	}
	if json.Unmarshal(body, &data) != nil || len(data.Groups) != 1 {
		return nil, fmt.Errorf("invalid Tensorust posts response")
	}
	group := data.Groups[0]
	if group.Status == "no_posts" && len(group.Posts) == 0 {
		return nil, nil
	}
	if group.Status != "ok" || len(group.Posts) == 0 || len(group.Posts) > 12 {
		return nil, fmt.Errorf("Tensorust public posts unavailable")
	}
	var items []Record
	for _, post := range group.Posts {
		match := postURL.FindStringSubmatch(post.URL)
		if match == nil {
			return nil, fmt.Errorf("invalid Instagram permalink")
		}
		text := fmt.Sprintf("%s\n%s\n%s", group.Profile, post.Date, post.URL)
		if post.Likes != nil {
			text += fmt.Sprintf("\nLikes: %d", *post.Likes)
		}
		if post.Comments != nil {
			text += fmt.Sprintf("\nComments: %d", *post.Comments)
		}
		items = append(items, Record{ID: "post:" + match[1], Name: group.Profile + " - " + match[1], Text: text, Link: post.URL})
	}
	return items, nil
}
