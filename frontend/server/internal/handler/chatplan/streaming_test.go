// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package chatplan

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/cenkalti/backoff/v7"
	"google.golang.org/genai"
	"google.golang.org/genai/interactions/models/apierrors"
	"google.golang.org/genai/interactions/models/interactions"

	"github.com/curioswitch/cookchat/common/cookchatdb"
)

func TestStreamGenerationError(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name         string
		err          error
		receivedText bool
		permanent    bool
	}{
		{"invalid settings", &apierrors.APIError{StatusCode: http.StatusBadRequest}, false, true},
		{"wrapped invalid settings", fmt.Errorf("wrapped: %w", &apierrors.APIError{StatusCode: http.StatusBadRequest}), false, true},
		{"invalid credentials", &apierrors.APIError{StatusCode: http.StatusForbidden}, false, true},
		{"rate limit", &apierrors.APIError{StatusCode: http.StatusTooManyRequests}, false, false},
		{"request timeout", &apierrors.APIError{StatusCode: http.StatusRequestTimeout}, false, false},
		{"server unavailable", &apierrors.APIError{StatusCode: http.StatusServiceUnavailable}, false, false},
		{"transport error", errors.New("connection reset"), false, false},
		{"partial answer", &apierrors.APIError{StatusCode: http.StatusServiceUnavailable}, true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := fmt.Errorf("stream: %w", tt.err)
			got := streamGenerationError(err, tt.receivedText)
			if errors.Is(got, backoff.ErrPermanent) != tt.permanent {
				t.Fatalf("streamGenerationError() = %v, want permanent=%v", got, tt.permanent)
			}
			if !errors.Is(got, err) {
				t.Fatalf("streamGenerationError() did not preserve original error: %v", got)
			}
		})
	}
}

func TestVisibleStreamingContent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		text string
		want string
	}{
		{
			name: "shows a normal answer as it arrives",
			text: "2日分の献立ですね。",
			want: "2日分の献立ですね。",
		},
		{
			name: "waits while the control prefix is still ambiguous",
			text: "GENERATED MEAL",
			want: "",
		},
		{
			name: "never exposes generated plan JSON",
			text: "GENERATED MEAL PLAN\n[[{\"title\":\"カレー\"}]]",
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := visibleStreamingContent(tt.text); got != tt.want {
				t.Fatalf("visibleStreamingContent(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}

type streamTransport struct {
	request []byte
	events  string
}

func (tr *streamTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer func() { _ = req.Body.Close() }()
	data, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, fmt.Errorf("reading chat request: %w", err)
	}
	tr.request = data
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(tr.events)),
	}, nil
}

func streamHandler(t *testing.T, tr *streamTransport) *Handler {
	t.Helper()
	client, err := genai.NewClient(t.Context(), &genai.ClientConfig{
		Backend: genai.BackendGeminiAPI, APIKey: "test", HTTPClient: &http.Client{Transport: tr},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &Handler{genAI: client}
}

func TestStreamPlan(t *testing.T) {
	t.Parallel()
	tr := &streamTransport{events: `data: {"event_type":"step.delta","index":0,"delta":{"type":"thought_summary","content":{"type":"text","text":"thinking"}}}

data: {"event_type":"step.delta","index":1,"delta":{"type":"text","text":"Try "}}

data: {"event_type":"step.delta","index":1,"delta":{"type":"text","text":"soup."}}

data: {"event_type":"step.delta","index":1,"delta":{"type":"text_annotation_delta","annotations":[{"type":"url_citation","url":"https://a.example/"},{"type":"url_citation","url":"https://a.example/"}]}}

data: {"event_type":"interaction.completed","interaction":{"id":"test","status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":"Try soup.","annotations":[{"type":"url_citation","url":"https://b.example/"}]}]}]}}

data: [DONE]

`}
	h := streamHandler(t, tr)
	history := chatHistory([]cookchatdb.ChatMessage{
		{Role: cookchatdb.ChatRoleUser, Content: "Hello"},
		{Role: cookchatdb.ChatRoleAssistant, Content: "What do you have?"},
		{Role: cookchatdb.ChatRoleUser, Content: "This"},
	}, &interactions.ImageContent{Data: new("YWJj"), MimeType: interactions.ImageContentMimeTypeImageJpeg.ToPointer()})
	var updates []string
	got, err := h.streamPlan(t.Context(), "plan meals", history, func(text string) error {
		updates = append(updates, text)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.text != "Try soup." || !slices.Equal(updates, []string{"Try ", "Try soup."}) ||
		!slices.Equal(got.urls, []string{"https://a.example/", "https://b.example/"}) {
		t.Fatalf("got %+v with updates %q", got, updates)
	}
	var body struct {
		Model  string              `json:"model"`
		Store  *bool               `json:"store"`
		Stream bool                `json:"stream"`
		Prompt string              `json:"system_instruction"`
		Config map[string]string   `json:"generation_config"`
		Tools  []map[string]string `json:"tools"`
		Input  []struct {
			Type    string              `json:"type"`
			Content []map[string]string `json:"content"`
		} `json:"input"`
	}
	if err := json.Unmarshal(tr.request, &body); err != nil {
		t.Fatal(err)
	}
	if body.Model != "gemini-4-hydrogen" || body.Store == nil || *body.Store || !body.Stream || body.Prompt != "plan meals" ||
		body.Config["thinking_level"] != "low" || len(body.Tools) != 1 || body.Tools[0]["type"] != "google_search" {
		t.Errorf("unexpected chat config: %s", tr.request)
	}
	if in := body.Input; len(in) != 3 || in[0].Type != "user_input" || len(in[0].Content) != 1 || in[0].Content[0]["text"] != "Hello" ||
		in[1].Type != "model_output" || len(in[1].Content) != 1 || in[1].Content[0]["text"] != "What do you have?" ||
		in[2].Type != "user_input" || len(in[2].Content) != 2 || in[2].Content[1]["data"] != "YWJj" || in[2].Content[1]["mime_type"] != "image/jpeg" {
		t.Errorf("unexpected history: %s", tr.request)
	}
}

func TestStreamPlanInterrupted(t *testing.T) {
	t.Parallel()
	const partial = "data: " + `{"event_type":"step.delta","index":0,"delta":{"type":"text","text":"partial"}}` + "\n\n"
	for _, tc := range []struct {
		name, events string
		permanent    bool
	}{
		{"no output", "data: [DONE]\n\n", false},
		{"connection lost", partial, true},
		{"invalid input", "data: " + `{"event_type":"error","error":{"code":"invalid_request","message":"bad input"}}` + "\n\n", true},
		{"no completion", partial + "data: [DONE]\n\n", true},
		{"failed status", partial + "data: " + `{"event_type":"interaction.completed","interaction":{"id":"test","status":"failed"}}` + "\n\n", true},
		{"error event", partial + "data: " + `{"event_type":"error","error":{"code":"unavailable","message":"busy"}}` + "\n\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := streamHandler(t, &streamTransport{events: tc.events})
			history := chatHistory([]cookchatdb.ChatMessage{{Role: cookchatdb.ChatRoleUser, Content: "dinner"}}, nil)
			got, err := h.streamPlan(t.Context(), "test", history, func(string) error { return nil })
			if got != nil || err == nil || errors.Is(err, backoff.ErrPermanent) != tc.permanent {
				t.Fatalf("got %v, %v, want failure with permanent=%v", got, err, tc.permanent)
			}
		})
	}
}
