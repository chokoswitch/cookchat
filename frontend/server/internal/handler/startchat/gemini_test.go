// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package startchat

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"firebase.google.com/go/v4/auth"
	"github.com/curioswitch/go-usegcp/middleware/firebaseauth/testutil"
	"google.golang.org/genai"

	frontendapi "github.com/curioswitch/cookchat/frontend/api/go"
	"github.com/curioswitch/cookchat/frontend/server/internal/i18n"
)

type roundTripFunc func(*http.Request) *http.Response

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	defer func() { _ = req.Body.Close() }()
	return f(req), nil
}

func geminiHandler(t *testing.T, transport roundTripFunc) *Handler {
	t.Helper()
	client, err := genai.NewClient(t.Context(), &genai.ClientConfig{
		Backend:    genai.BackendGeminiAPI,
		APIKey:     "server-key",
		HTTPClient: &http.Client{Transport: transport},
	})
	if err != nil {
		t.Fatal(err)
	}
	return NewHandler(client, nil, nil)
}

func TestStartChatGemini(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		locale, language, greeting string
		provider                   frontendapi.StartChatRequest_ModelProvider
	}{
		{"ja", "ja-JP", "こんにちは！", frontendapi.StartChatRequest_MODEL_PROVIDER_UNSPECIFIED},
		{"en", "en-US", "Hello!", frontendapi.StartChatRequest_MODEL_PROVIDER_GOOGLE_GENAI},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			t.Parallel()
			var requests int
			h := geminiHandler(t, func(req *http.Request) *http.Response {
				requests++
				if req.Method != http.MethodPost || req.Header.Get("X-Goog-Api-Key") != "server-key" ||
					req.Header.Get("Content-Type") != "application/json" {
					t.Fatal("expected an authenticated JSON POST")
				}
				if requests == 1 {
					if req.URL.Path != "/v1beta/interactions" {
						t.Fatalf("unexpected create endpoint %s", req.URL.Path)
					}
					var setup struct {
						Model  string `json:"model"`
						Store  *bool  `json:"store"`
						Prompt string `json:"system_instruction"`
						Config struct {
							Speech []struct {
								Language string `json:"language"`
								Voice    string `json:"voice"`
							} `json:"speech_config"`
						} `json:"generation_config"`
						Tools []struct {
							Type       string `json:"type"`
							Name       string `json:"name"`
							Parameters struct {
								Required []string `json:"required"`
							} `json:"parameters"`
						} `json:"tools"`
					}
					if err := json.NewDecoder(req.Body).Decode(&setup); err != nil {
						t.Fatal(err)
					}
					if setup.Model != "gemini-live-1" || setup.Store == nil || *setup.Store || !strings.Contains(setup.Prompt, "pancakes") {
						t.Fatal("expected a non-stored Gemini Live 1 interaction with recipe context")
					}
					if s := setup.Config.Speech; len(s) != 1 || s[0].Language != tc.language || s[0].Voice != "Leda" {
						t.Fatalf("unexpected speech config: %+v", s)
					}
					if tools := setup.Tools; len(tools) != 2 ||
						tools[0].Type != "function" || tools[0].Name != "navigate_to_step" ||
						strings.Join(tools[0].Parameters.Required, ",") != "step" ||
						tools[1].Type != "function" || tools[1].Name != "navigate_to_ingredients" {
						t.Fatalf("unexpected tools: %+v", tools)
					}
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"id":"int_1"}`))}
				}
				if req.URL.Path != "/v1beta/interactions/int_1/auth_tokens" {
					t.Fatalf("unexpected token endpoint %s", req.URL.Path)
				}
				body, err := io.ReadAll(req.Body)
				if err != nil || string(body) != "{}" {
					t.Fatalf("unexpected token request: %s, %v", body, err)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"auth_token":"auth_tokens/test"}`))}
			})

			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
			req.Header.Set("Accept-Language", tc.locale)
			i18n.Middleware()(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				ctx := testutil.ContextWithToken(r.Context(), &auth.Token{UID: "cook"}, "")
				res, err := h.StartChat(ctx, &frontendapi.StartChatRequest{
					Recipe:        &frontendapi.StartChatRequest_RecipeText{RecipeText: "pancakes"},
					ModelProvider: tc.provider,
				})
				if err != nil {
					t.Fatal(err)
				}
				if requests != 2 || res.GetSessionId() != "int_1" || res.GetChatApiKey() != "auth_tokens/test" ||
					res.GetChatModel() != "gemini-live-1" || res.GetStartMessage() != tc.greeting || res.GetChatInstructions() != "" {
					t.Fatalf("unexpected StartChat response: %v", res)
				}
			})).ServeHTTP(httptest.NewRecorder(), req)
		})
	}
}

func TestGeminiSessionCreationFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name             string
		create, token    string
		status, requests int
	}{
		{"create rejected", `{"error":"bad request"}`, "", http.StatusBadRequest, 1},
		{"missing ID", `{}`, "", http.StatusOK, 1},
		{"token rejected", `{"id":"int_1"}`, `{}`, http.StatusForbidden, 2},
		{"legacy token", `{"id":"int_1"}`, `{"name":"auth_tokens/test"}`, http.StatusOK, 2},
		{"unscoped token", `{"id":"int_1"}`, `{"auth_token":"server-key"}`, http.StatusOK, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			requests := 0
			h := geminiHandler(t, func(_ *http.Request) *http.Response {
				requests++
				status := http.StatusOK
				if requests == tc.requests {
					status = tc.status
				}
				body := tc.create
				if requests == 2 {
					body = tc.token
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
			})
			res, err := h.startChatGemini(t.Context(), "pancakes")
			if res != nil || err == nil || requests != tc.requests {
				t.Fatalf("got %v, %v after %d requests", res, err, requests)
			}
		})
	}
}
