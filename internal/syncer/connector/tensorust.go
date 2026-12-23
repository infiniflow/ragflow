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
	"io"
	"strings"

	"ragflow/internal/syncer/connector/tensorust"
)

type TensorustConnector struct {
	source tensorust.Source
}

func NewTensorustConnector(config map[string]any) (*TensorustConnector, error) {
	field := func(key string) string { v, _ := config[key].(string); return strings.TrimSpace(v) }
	browserLink, _ := config["browser_link"].(bool)
	source := tensorust.Source{Product: field("product"), Query: field("query"), Location: field("location"), BrowserLink: browserLink}
	if err := source.Validate(); err != nil {
		return nil, &ConnectorValidationError{Message: err.Error()}
	}
	return &TensorustConnector{source: source}, nil
}

func (c *TensorustConnector) Validate(context.Context) error {
	return c.source.Validate()
}

func (c *TensorustConnector) ValidateConnectorSetting(ctx context.Context, _ map[string]any) error {
	ctx, cancel := context.WithTimeout(ctx, connectorSettingValidationTimeout)
	defer cancel()
	_, err := c.source.Read(ctx)
	return err
}

// OpenSync reads one bounded sample. Publication dates are not modification
// times: a salary or engagement count may change on an older item.
func (c *TensorustConnector) OpenSync(ctx context.Context, _ SyncRequest) (SyncSession, error) {
	records, err := c.source.Read(ctx)
	if err != nil {
		return nil, err
	}
	docs := make([]SourceDocument, 0, len(records))
	for _, record := range records {
		metadata := map[string]any{"link": record.Link, "product": c.source.Product}
		if record.Comparison != "" {
			metadata["comparison_url"] = record.Comparison
		}
		docs = append(docs, SourceDocument{
			SourceID: "tensorust:" + record.ID, SemanticIdentifier: record.Name,
			Extension: ".txt", Blob: []byte(record.Text), SizeBytes: int64(len(record.Text)), Metadata: metadata,
			Fingerprint: stableFingerprint(map[string]any{"text": record.Text, "metadata": metadata}),
		})
	}
	return &tensorustSession{docs: docs}, nil
}

// A public sample is not a deletion inventory.
func (*TensorustConnector) OpenPrune(context.Context, PruneRequest) (PruneSession, error) {
	return nil, ErrPruneUnsupported
}

type tensorustSession struct{ docs []SourceDocument }

func (s *tensorustSession) NextBatch(ctx context.Context) (SyncBatch, error) {
	if err := ctx.Err(); err != nil {
		return SyncBatch{}, err
	}
	if len(s.docs) == 0 {
		return SyncBatch{}, io.EOF
	}
	docs := s.docs
	s.docs = nil
	return SyncBatch{Documents: docs}, nil
}

func (s *tensorustSession) Close() error { s.docs = nil; return nil }
