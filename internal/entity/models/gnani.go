package models

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"ragflow/internal/common"
)

// Gnani uses a static catalog. Its chat API does not expose GET /v1/models.
type gnaniModel struct{ *DummyModel }

func newGnaniModel(urls map[string]string, suffix URLSuffix) *gnaniModel {
	driver := NewDummyModel(urls, suffix)
	// The custom API-key header must never follow a redirect to another host.
	driver.baseModel.httpClient = &http.Client{Transport: common.GetSSRFHTTPClient().Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	driver.baseModel.authHeader = func(c *APIConfig) (string, string) { return "X-API-Key-ID", strings.TrimSpace(*c.ApiKey) }
	return &gnaniModel{driver}
}

func (m *gnaniModel) Name() string { return "Gnani AI" }

func (m *gnaniModel) NewInstance(urls map[string]string) ModelDriver {
	return newGnaniModel(urls, m.baseModel.URLSuffix)
}

func (m *gnaniModel) endpoint(c *APIConfig, suffix string) (string, error) {
	if err := m.baseModel.APIConfigCheck(c); err != nil {
		return "", err
	}
	return m.baseModel.EndpointURL(c, suffix)
}

func gnaniChatBody(name string, msg []Message, cfg *ChatConfig, stream bool) (map[string]any, error) {
	if len(msg) == 0 {
		return nil, fmt.Errorf("messages are required")
	}
	body := buildRequestBody(cfg, name, msg, stream)
	// Evon rejects unrecognized OpenAI extensions.
	delete(body, "do_sample")
	if cfg != nil {
		setOpt(body, "enable_thinking", cfg.Thinking)
		setOpt(body, "reasoning_effort", cfg.Effort)
	}
	if stream {
		body["stream_options"] = map[string]bool{"include_usage": true}
	}
	return body, nil
}

func (m *gnaniModel) ChatWithMessages(ctx context.Context, name string, msg []Message, c *APIConfig, cfg *ChatConfig, usage *common.ModelUsage) (*ChatResponse, error) {
	url, err := m.endpoint(c, m.baseModel.URLSuffix.Chat)
	if err != nil {
		return nil, err
	}
	body, err := gnaniChatBody(name, msg, cfg, false)
	if err != nil {
		return nil, err
	}
	data, err := m.baseModel.doRequest(ctx, url, c, body, nonStreamCallTimeout)
	if err != nil {
		return nil, err
	}
	return HandleNonStreamingResponse(ctx, data, usage, cfg, OpenAIParserConfig)
}

func (m *gnaniModel) ChatStreamlyWithSender(ctx context.Context, name string, msg []Message, c *APIConfig, cfg *ChatConfig, usage *common.ModelUsage, send func(*string, *string) error) error {
	if send == nil {
		return fmt.Errorf("sender is required")
	}
	if err := validateStreamConfig(cfg); err != nil {
		return err
	}
	url, err := m.endpoint(c, m.baseModel.URLSuffix.Chat)
	if err != nil {
		return err
	}
	body, err := gnaniChatBody(name, msg, cfg, true)
	if err != nil {
		return err
	}
	return m.baseModel.doStreamRequest(ctx, url, c, body, streamCallTimeout, func(r io.ReadCloser) error {
		return HandleStreamingResponse(r, usage, cfg, OpenRouterParserConfig, send)
	})
}
