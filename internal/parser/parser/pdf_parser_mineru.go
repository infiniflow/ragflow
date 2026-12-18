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

package parser

import (
	"context"
	"fmt"
	"ragflow/internal/common"
	"strings"
	"time"

	models "ragflow/internal/entity/models"
)

const minerUPollTimeout = 30 * time.Second
const minerUPollInterval = 200 * time.Millisecond

func parsePDFWithMinerU(ctx context.Context, filename string, data []byte, parser *PDFParser) ParseResult {
	if len(data) == 0 {
		return emptyPDFResult(filename)
	}
	providerCfg := models.MinerUProviderConfigFromAPIKey(parser.MinerUAPIKey)

	apiServer := strings.TrimSpace(parser.MinerUAPIServer)
	if apiServer == "" {
		apiServer = providerCfg.APIServer
	}
	if apiServer == "" {
		apiServer = strings.TrimSpace(common.GetEnv(common.EnvMineruAPIServer))
	}
	if apiServer == "" {
		return ParseResult{Err: fmt.Errorf("parser: MinerU requires mineru_apiserver or MINERU_APISERVER")}
	}

	apiKey := providerCfg.AccessToken
	if apiKey == "" && !providerCfg.IsProviderJSON {
		apiKey = strings.TrimSpace(parser.MinerUAPIKey)
	}
	if apiKey == "" {
		apiKey = strings.TrimSpace(common.GetEnv(common.EnvMineruAPIKey))
	}

	backend := models.ResolveMinerUBackend(parser.MinerUBackend, parser.MinerUAPIKey)
	serverURL := models.ResolveMinerUServerURL(parser.MinerUServerURL, parser.MinerUAPIKey)
	if _, ok := models.ValidMinerUBackends[backend]; !ok {
		return ParseResult{Err: models.ValidateMinerUConfig(backend, serverURL)}
	}
	configured := parser.MinerUTimeoutConfigured
	timeout := parser.MinerUPollTimeout
	if !configured {
		envVal := strings.TrimSpace(common.GetEnv(common.EnvMineruTimeout))
		if envVal == "" {
			envVal = strings.TrimSpace(common.GetEnv("MINERU_TIMEOUT_SECONDS"))
		}
		if d, ok := parseMinerUTimeoutSetupValue(envVal); ok {
			timeout = d
			configured = true
		}
	}
	if configured {
		timeout = ClampMinerUTimeout(timeout)
	}

	if models.IsMinerUCloudBase(apiServer) {
		if err := models.ValidateMinerUConfigForAPI(backend, serverURL, true); err != nil {
			return ParseResult{Err: err}
		}
		cloudCtx := ctx
		cloudTimeout := models.DefaultMinerUV1ParseTimeout
		if configured {
			cloudTimeout = timeout
		}
		if cloudTimeout > 0 {
			var cancel context.CancelFunc
			cloudCtx, cancel = context.WithTimeout(ctx, cloudTimeout)
			defer cancel()
		}
		parsed, err := models.ParseMinerUCloud(cloudCtx, apiServer, apiKey, filename, data, backend, "", "")
		if err != nil {
			return ParseResult{Err: fmt.Errorf("parser: MinerU cloud: %w", err)}
		}
		return minerUMarkdownResult(ctx, filename, parsed)
	}

	v1Timeout := models.DefaultMinerUV1ParseTimeout
	if configured {
		v1Timeout = timeout
	}
	probeCtx := ctx
	if v1Timeout > 0 {
		var cancelProbe context.CancelFunc
		probeCtx, cancelProbe = context.WithTimeout(ctx, v1Timeout)
		defer cancelProbe()
	}
	v1, err := models.MinerUSupportsV1(probeCtx, apiServer, apiKey)
	if err != nil {
		return ParseResult{Err: fmt.Errorf("parser: MinerU probe: %w", err)}
	}
	if err := models.ValidateMinerUConfigForAPI(backend, serverURL, v1); err != nil {
		return ParseResult{Err: err}
	}
	if v1 {
		parsed, err := models.ParseMinerUV1(ctx, apiServer, apiKey, filename, data, backend, "", v1Timeout)
		if err != nil {
			return ParseResult{Err: fmt.Errorf("parser: MinerU V1: %w", err)}
		}
		return minerUMarkdownResult(ctx, filename, parsed)
	}

	driver := models.NewMinerLocalUModel(
		map[string]string{"default": apiServer},
		models.URLSuffix{DocumentParse: "file_parse", Task: "tasks"},
	)
	apiConfig := &models.APIConfig{
		BaseURL: &apiServer,
	}
	if apiKey != "" {
		apiConfig.ApiKey = &apiKey
	}

	parseFileConfig := &models.ParseFileConfig{ServerURL: serverURL}
	task, err := driver.ParseFile(ctx, &backend, data, nil, apiConfig, parseFileConfig, nil)
	if err != nil {
		return ParseResult{Err: fmt.Errorf("parser: MinerU submit: %w", err)}
	}
	pollTimeout := minerUPollTimeout
	if configured {
		pollTimeout = timeout
	}
	content, err := pollMinerUTask(ctx, driver, task.TaskID, apiConfig, pollTimeout)
	if err != nil {
		return ParseResult{Err: fmt.Errorf("parser: MinerU result: %w", err)}
	}
	pageCount := 0
	if strings.TrimSpace(content) != "" {
		pageCount = 1
	}
	return pdfMarkdownToResult(ctx, filename, content, pageCount)
}

func minerUMarkdownResult(ctx context.Context, filename string, parsed *models.MinerUV1Result) ParseResult {
	if parsed != nil {
		if items, pageCount := minerUItemsFromZip(parsed.Zip); len(items) > 0 {
			return pdfItemsToResult(filename, items, pageCount)
		}
	}
	content := ""
	if parsed != nil {
		content = parsed.Markdown
	}
	if strings.TrimSpace(content) == "" {
		return ParseResult{Err: fmt.Errorf("parser: MinerU result is empty")}
	}
	return pdfMarkdownToResult(ctx, filename, content, 1)
}

func pollMinerUTask(ctx context.Context, driver *models.MinerULocalModel, taskID string, apiConfig *models.APIConfig, timeout time.Duration) (string, error) {
	if timeout <= 0 {
		timeout = minerUPollTimeout
	}
	deadline := time.Now().Add(timeout)
	// Each status call can wait up to its own request timeout, which is longer
	// than a short poll budget can be. Bound the call by the poll deadline too,
	// otherwise a slow status response outlives the budget and its content is
	// returned as if the poll had succeeded in time.
	pollCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	var lastErr error
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		task, err := driver.ShowTask(pollCtx, taskID, apiConfig)
		if pollCtx.Err() != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return "", ctxErr
			}
			cause := lastErr
			if cause == nil {
				cause = err
			}
			if cause == nil {
				cause = context.DeadlineExceeded
			}
			return "", fmt.Errorf("timed out after %s waiting for MinerU task %s: %w", timeout, taskID, cause)
		}
		if err == nil {
			for _, segment := range task.Segments {
				if strings.TrimSpace(segment.Content) != "" {
					return segment.Content, nil
				}
			}
			lastErr = fmt.Errorf("empty MinerU task content")
		} else {
			lastErr = err
		}
		// A cancelled run has to leave the poll at once. Sleeping the scan
		// interval, let alone the remaining timeout, keeps an ingestion worker
		// polling a server it will never accept a result from.
		wait := time.Until(deadline)
		if wait <= 0 {
			return "", fmt.Errorf("timed out after %s waiting for MinerU task %s: %w", timeout, taskID, lastErr)
		}
		if wait > minerUPollInterval {
			wait = minerUPollInterval
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-timer.C:
		}
	}
}
