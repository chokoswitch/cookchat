// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package gemini

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"

	"google.golang.org/genai"

	"github.com/curioswitch/cookchat/common/config"
)

type transport func(*http.Request) *http.Response

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer func() { _ = req.Body.Close() }()
	return f(req), nil
}

func testClient(t *testing.T, backend genai.Backend, f transport) *Client {
	t.Helper()
	return NewClient(testSDK(t, backend, f), config.Gemini{})
}

func testSDK(t *testing.T, backend genai.Backend, f transport) *genai.Client {
	t.Helper()
	cfg := &genai.ClientConfig{Backend: backend, HTTPClient: &http.Client{Transport: f}}
	if backend == genai.BackendVertexAI {
		cfg.Project, cfg.Location = "cookchat-test", "global"
	} else {
		cfg.APIKey = "test-key"
	}
	client, err := genai.NewClient(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func response(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestGenerateJSON(t *testing.T) {
	t.Parallel()
	for _, backend := range []genai.Backend{genai.BackendGeminiAPI, genai.BackendVertexAI} {
		t.Run(backend.String(), func(t *testing.T) {
			t.Parallel()
			client := testClient(t, backend, func(req *http.Request) *http.Response {
				path := "/v1/interactions"
				if backend == genai.BackendVertexAI {
					path = "/v1beta1/projects/cookchat-test/locations/global/interactions"
				} else if req.Header.Get("X-Goog-Api-Key") != "test-key" {
					t.Error("missing Gemini API key")
				}
				if req.Method != http.MethodPost || req.URL.EscapedPath() != path {
					t.Errorf("got %s %s, want POST %s", req.Method, req.URL.EscapedPath(), path)
				}
				var body struct {
					Model  string `json:"model"`
					Store  *bool  `json:"store"`
					Prompt string `json:"system_instruction"`
					Input  []struct {
						Text string `json:"text"`
					} `json:"input"`
					Format struct {
						Type     string         `json:"type"`
						MimeType string         `json:"mime_type"`
						Schema   map[string]any `json:"schema"`
					} `json:"response_format"`
				}
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if body.Model != "gemini-4-hydrogen" || body.Store == nil || *body.Store || body.Prompt != "plan" ||
					len(body.Input) != 2 || body.Input[0].Text != "first" || body.Input[1].Text != "second" ||
					body.Format.Type != "text" || body.Format.MimeType != "application/json" || body.Format.Schema["type"] != "array" {
					t.Errorf("unexpected interaction: %+v", body)
				}
				return response(200, `{"status":"completed","steps":[{"type":"thought"},{"type":"model_output","content":[{"type":"text","text":"[1,"},{"type":"text","text":"2]"}]}]}`)
			})
			got, err := GenerateJSON[[]int](t.Context(), client, "plan", map[string]any{"type": "array"}, "first", "second")
			if err != nil || len(got) != 2 || got[0] != 1 || got[1] != 2 {
				t.Fatalf("got %v, %v", got, err)
			}
		})
	}
}

func TestGenerateJSONErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"invalid request", 400, `{"error":{"code":"invalid_request","message":"invalid model"}}`},
		{"incomplete output", 200, `{"status":"incomplete","steps":[{"type":"model_output","content":[{"type":"text","text":"{}"}]}]}`},
		{"missing output", 200, `{"status":"completed"}`},
		{"invalid JSON", 200, `{"status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":"{"}]}]}`},
		{"null output", 200, `{"status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":"null"}]}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			attempts := 0
			client := testClient(t, genai.BackendGeminiAPI, func(*http.Request) *http.Response {
				attempts++
				return response(tc.status, tc.body)
			})
			_, err := GenerateJSON[struct{}](t.Context(), client, "test", map[string]any{"type": "object"}, "input")
			if err == nil || attempts != 1 {
				t.Fatalf("got %v after %d attempts, want an error after one attempt", err, attempts)
			}
		})
	}
}

func TestGenerateJSONTransientErrors(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		attempts := 0
		client := testClient(t, genai.BackendGeminiAPI, func(*http.Request) *http.Response {
			attempts++
			switch attempts {
			case 1:
				return response(http.StatusTooManyRequests, `{"error":{"code":429,"message":"busy"}}`)
			case 2:
				return response(http.StatusServiceUnavailable, `{"error":{"code":"unavailable","message":"unavailable"}}`)
			default:
				return response(http.StatusOK, `{"status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":"{}"}]}]}`)
			}
		})
		_, err := GenerateJSON[struct{}](t.Context(), client, "test", map[string]any{"type": "object"}, "input")
		if err != nil || attempts != 3 {
			t.Fatalf("got %v after %d attempts, want success on the third attempt", err, attempts)
		}
	})
}

func TestGenerateImage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, steps, wantType string
	}{
		{"text then jpeg", `[{"type":"model_output","content":[{"type":"text","text":"photo"},{"type":"image","mime_type":"image/jpeg","data":"YWJj"}]}]`, "image/jpeg"},
		{"thought then png", `[{"type":"thought","summary":[{"type":"image","mime_type":"image/jpeg","data":"eA=="}]},{"type":"model_output","content":[{"type":"image","mime_type":"image/png","data":"YWJj"}]}]`, "image/png"},
		{"thought only", `[{"type":"thought","summary":[{"type":"image","mime_type":"image/jpeg","data":"eA=="}]}]`, ""},
		{"text only", `[{"type":"model_output","content":[{"type":"text","text":"no photo"}]}]`, ""},
		{"empty", `[]`, ""},
		{"missing data", `[{"type":"model_output","content":[{"type":"image","mime_type":"image/png"}]}]`, ""},
		{"unsupported", `[{"type":"model_output","content":[{"type":"image","mime_type":"image/webp","data":"YWJj"}]}]`, ""},
		{"invalid base64", `[{"type":"model_output","content":[{"type":"image","mime_type":"image/jpeg","data":"!"}]}]`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := testClient(t, genai.BackendGeminiAPI, func(req *http.Request) *http.Response {
				var body struct {
					Model  string            `json:"model"`
					Store  *bool             `json:"store"`
					Format map[string]string `json:"response_format"`
					Config map[string]string `json:"generation_config"`
				}
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if body.Model != "gemini-nano-banana-3" || body.Store == nil || *body.Store ||
					body.Format["type"] != "image" || body.Format["delivery"] != "inline" || body.Format["mime_type"] != "image/jpeg" || body.Config["thinking_level"] != "minimal" {
					t.Errorf("unexpected image request: %+v", body)
				}
				return response(200, `{"status":"completed","steps":`+tc.steps+`}`)
			})
			got, err := GenerateImage(t.Context(), client, "draw", "soup")
			if tc.wantType == "" {
				if err == nil || (tc.name != "invalid base64" && !errors.Is(err, ErrNoImage)) {
					t.Errorf("unexpected missing image error: %v", err)
				}
				return
			}
			if err != nil || got.MIMEType != tc.wantType || string(got.Data) != "abc" {
				t.Fatalf("got image %v, %v", got, err)
			}
		})
	}
}
