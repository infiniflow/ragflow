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

package common

import "strings"

const wikiTopicPathSeparator = "/"

// GeneralWikiTopic is the fallback topic for pages that cannot be assigned to
// a topic emitted by the MAP stage.
const GeneralWikiTopic = "General"

// NormalizeWikiTopicPath canonicalizes a materialized Wiki topic path while
// preserving its human-readable segments. A one-segment topic is a valid root
// path; empty segments are discarded.
func NormalizeWikiTopicPath(topic string) string {
	parts := strings.Split(topic, wikiTopicPathSeparator)
	normalized := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.Join(strings.Fields(strings.TrimSpace(part)), " ")
		if part != "" {
			normalized = append(normalized, part)
		}
	}
	return strings.Join(normalized, wikiTopicPathSeparator)
}

// WikiTopicLeaf returns the last segment of a normalized Wiki topic path.
func WikiTopicLeaf(topic string) string {
	topic = NormalizeWikiTopicPath(topic)
	if topic == "" {
		return ""
	}
	if i := strings.LastIndex(topic, wikiTopicPathSeparator); i >= 0 {
		return topic[i+1:]
	}
	return topic
}
