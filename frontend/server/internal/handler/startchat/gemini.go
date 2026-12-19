// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package startchat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	frontendapi "github.com/curioswitch/cookchat/frontend/api/go"
	"github.com/curioswitch/cookchat/frontend/server/internal/i18n"
)

// Live Interactions binds the prompt and tools to the interaction before the
// browser is issued a credential for that interaction alone.
// https://aistudio.google.com/docs/live-api/live-interactions#webrtc
func (h *Handler) startChatGemini(ctx context.Context, prompt string) (*frontendapi.StartChatResponse, error) {
	const model = "gemini-live-1"
	language := "ja-JP"
	if i18n.UserLanguage(ctx) == "en" {
		language = "en-US"
	}

	setup := map[string]any{
		"model":              model,
		"store":              false,
		"system_instruction": prompt,
		"generation_config": map[string]any{
			"speech_config": []map[string]string{{"voice": "Leda", "language": language}},
		},
		"tools": []map[string]any{
			{
				"type":        "function",
				"name":        "navigate_to_step",
				"description": "Navigate to the requested recipe step before reading it aloud.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"step": map[string]any{"type": "integer", "minimum": 1, "description": "The step number, starting at 1."},
					},
					"required": []string{"step"},
				},
			},
			{
				"type":        "function",
				"name":        "navigate_to_ingredients",
				"description": "Navigate to the ingredients list before reading it aloud.",
				"parameters":  map[string]any{"type": "object", "properties": map[string]any{}},
			},
		},
	}

	var interaction struct {
		ID string `json:"id"`
	}
	if err := h.postInteraction(ctx, "", setup, &interaction); err != nil {
		return nil, fmt.Errorf("startchat: creating Gemini interaction: %w", err)
	}
	if interaction.ID == "" {
		return nil, errors.New("startchat: missing Gemini interaction ID")
	}

	var token struct {
		AuthToken string `json:"auth_token"`
	}
	if err := h.postInteraction(ctx, "/"+url.PathEscape(interaction.ID)+"/auth_tokens", struct{}{}, &token); err != nil {
		return nil, fmt.Errorf("startchat: issuing Gemini interaction token: %w", err)
	}
	if value, ok := strings.CutPrefix(token.AuthToken, "auth_tokens/"); !ok || value == "" {
		return nil, errors.New("startchat: invalid Gemini interaction token")
	}

	return &frontendapi.StartChatResponse{
		ChatApiKey: token.AuthToken,
		ChatModel:  model,
		SessionId:  interaction.ID,
	}, nil
}

// The Go SDK's AuthTokens service targets BidiGenerateContent. Live Interactions
// uses a separate, interaction-scoped REST endpoint.
func (h *Handler) postInteraction(ctx context.Context, path string, body, result any) error {
	cfg := h.genAI.ClientConfig()
	endpoint := strings.TrimRight(cfg.HTTPOptions.BaseURL, "/") + "/v1beta/interactions" + path
	data, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encoding request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Goog-Api-Key", cfg.APIKey)
	res, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("sending request: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode < http.StatusOK || res.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("unexpected HTTP status %d", res.StatusCode)
	}
	if err := json.NewDecoder(res.Body).Decode(result); err != nil {
		return fmt.Errorf("decoding response: %w", err)
	}
	return nil
}
