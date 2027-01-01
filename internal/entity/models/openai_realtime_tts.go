//
//  Copyright 2027 The InfiniFlow Authors. All Rights Reserved.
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

package models

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"ragflow/internal/common"

	"github.com/gorilla/websocket"
)

// OpenAI replaces tts-1 with a Realtime model, which /v1/audio/speech does not
// serve: speech is requested over a WebSocket and arrives as raw PCM.
// https://developers.openai.com/api/docs/guides/text-to-speech
const (
	openAIRealtimeSampleRate  = 24000
	openAIRealtimeMaxMessage  = 16 << 20
	openAIRealtimeIdleTimeout = time.Minute
	openAIRealtimeReadAloud   = "Read the user's text aloud exactly as written. Do not answer it, translate it, or add or remove words."
)

func (o *OpenAIModel) usesRealtimeTTS(modelName *string) bool {
	// Providers that reuse this driver serve their own speech endpoint.
	return !o.skipTTSVoiceValidation && modelName != nil && strings.HasPrefix(*modelName, "gpt-realtime")
}

// realtimeSpeech asks for one spoken response and passes each PCM chunk
// (24 kHz, mono, 16-bit little-endian) to onAudio.
func (o *OpenAIModel) realtimeSpeech(ctx context.Context, modelName, text *string, apiConfig *APIConfig, ttsConfig *TTSConfig, onAudio func([]byte) error) error {
	if err := o.baseModel.APIConfigCheck(apiConfig); err != nil {
		return err
	}
	if text == nil || *text == "" {
		return fmt.Errorf("audio content is empty")
	}
	var params map[string]interface{}
	if ttsConfig != nil {
		params = ttsConfig.Params
	}
	voice, _ := params["voice"].(string)
	if strings.TrimSpace(voice) == "" {
		return fmt.Errorf("voice is required")
	}

	endpoint, err := o.baseModel.EndpointURL(apiConfig, "realtime")
	if err != nil {
		return err
	}
	// A WebSocket dial skips the HTTP client, so run its URL check here.
	if _, _, err := common.AssertURLSafeWithContext(ctx, endpoint); err != nil {
		return err
	}
	// https becomes wss and http becomes ws.
	endpoint = "ws" + strings.TrimPrefix(endpoint, "http") + "?model=" + url.QueryEscape(*modelName)

	// applyAuth works on a request, so borrow the headers of an empty one.
	auth := &http.Request{Header: http.Header{}}
	o.baseModel.applyAuth(auth, apiConfig)

	dialer := websocket.Dialer{NetDialContext: common.SSRFDialContext(), HandshakeTimeout: websocket.DefaultDialer.HandshakeTimeout}
	conn, resp, err := dialer.DialContext(ctx, endpoint, auth.Header)
	if err != nil {
		if resp != nil {
			defer resp.Body.Close()
			body, _ := readModelErrorBody(resp.Body)
			return fmt.Errorf("OpenAI realtime TTS: connect: %s, body: %s", resp.Status, string(body))
		}
		return fmt.Errorf("OpenAI realtime TTS: connect: %w", err)
	}
	defer conn.Close()
	conn.SetReadLimit(openAIRealtimeMaxMessage)
	// ReadMessage takes no context, so closing the connection unblocks it.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	instructions := openAIRealtimeReadAloud
	if extra, ok := params["instructions"].(string); ok && strings.TrimSpace(extra) != "" {
		instructions += "\n" + extra
	}
	output := map[string]any{
		"format": map[string]any{"type": "audio/pcm", "rate": openAIRealtimeSampleRate},
		"voice":  voice,
	}
	// response.create takes a voice and a format but no speed, which is a session setting.
	if speed, ok := params["speed"]; ok {
		err = conn.WriteJSON(map[string]any{
			"type": "session.update",
			"session": map[string]any{
				"type":  "realtime",
				"audio": map[string]any{"output": map[string]any{"speed": speed}},
			},
		})
		if err != nil {
			return fmt.Errorf("OpenAI realtime TTS: send speed: %w", err)
		}
	}
	err = conn.WriteJSON(map[string]any{
		"type": "response.create",
		"response": map[string]any{
			"conversation":      "none",
			"output_modalities": []string{"audio"},
			"instructions":      instructions,
			"audio":             map[string]any{"output": output},
			"input": []any{map[string]any{
				"type":    "message",
				"role":    "user",
				"content": []any{map[string]any{"type": "input_text", "text": *text}},
			}},
		},
	})
	if err != nil {
		return fmt.Errorf("OpenAI realtime TTS: send request: %w", err)
	}

	received := false
	for {
		// The stream path has no overall deadline, so bound the silence.
		if err := conn.SetReadDeadline(time.Now().Add(openAIRealtimeIdleTimeout)); err != nil {
			return fmt.Errorf("OpenAI realtime TTS: set deadline: %w", err)
		}
		_, message, err := conn.ReadMessage()
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				err = ctxErr
			}
			return fmt.Errorf("OpenAI realtime TTS: read: %w", err)
		}
		var event struct {
			Type  string `json:"type"`
			Delta string `json:"delta"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
			Response struct {
				Status        string          `json:"status"`
				StatusDetails json.RawMessage `json:"status_details"`
			} `json:"response"`
		}
		if err := json.Unmarshal(message, &event); err != nil {
			return fmt.Errorf("OpenAI realtime TTS: decode event: %w", err)
		}

		switch event.Type {
		case "response.output_audio.delta":
			pcm, err := base64.StdEncoding.DecodeString(event.Delta)
			if err != nil {
				return fmt.Errorf("OpenAI realtime TTS: decode audio: %w", err)
			}
			if len(pcm) == 0 {
				continue
			}
			received = true
			if err := onAudio(pcm); err != nil {
				return err
			}
		case "response.done":
			// Anything but "completed" leaves the speech cut short.
			if event.Response.Status != "completed" {
				return fmt.Errorf("OpenAI realtime TTS: response %s: %s", event.Response.Status, string(event.Response.StatusDetails))
			}
			if !received {
				return fmt.Errorf("OpenAI realtime TTS: response has no audio")
			}
			return nil
		case "error":
			if event.Error != nil {
				return fmt.Errorf("OpenAI realtime TTS: %s", event.Error.Message)
			}
			return fmt.Errorf("OpenAI realtime TTS: %s", string(message))
		}
	}
}

// realtimeAudio collects a whole response. The Realtime API has no MP3, so any
// format other than raw "pcm" is returned as WAV.
func (o *OpenAIModel) realtimeAudio(ctx context.Context, modelName, text *string, apiConfig *APIConfig, ttsConfig *TTSConfig) (*TTSResponse, error) {
	var pcm bytes.Buffer
	err := o.realtimeSpeech(ctx, modelName, text, apiConfig, ttsConfig, func(chunk []byte) error {
		pcm.Write(chunk)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if wantsRawPCM(ttsConfig) {
		return &TTSResponse{Audio: pcm.Bytes(), MediaType: "audio/pcm"}, nil
	}
	return &TTSResponse{Audio: pcm16MonoWAV(pcm.Bytes(), openAIRealtimeSampleRate), MediaType: "audio/wav"}, nil
}

func wantsRawPCM(ttsConfig *TTSConfig) bool {
	if ttsConfig == nil {
		return false
	}
	format := ttsConfig.Format
	if format == "" {
		format, _ = ttsConfig.Params["response_format"].(string)
	}
	return format == "pcm"
}

// pcm16MonoWAV puts the 44-byte RIFF header in front of 16-bit mono PCM.
func pcm16MonoWAV(pcm []byte, sampleRate uint32) []byte {
	wav := make([]byte, 44, 44+len(pcm))
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(36+len(pcm)))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1) // PCM
	binary.LittleEndian.PutUint16(wav[22:], 1) // mono
	binary.LittleEndian.PutUint32(wav[24:], sampleRate)
	binary.LittleEndian.PutUint32(wav[28:], sampleRate*2)
	binary.LittleEndian.PutUint16(wav[32:], 2)
	binary.LittleEndian.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], uint32(len(pcm)))
	return append(wav, pcm...)
}
