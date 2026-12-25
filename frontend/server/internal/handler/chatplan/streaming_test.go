// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package chatplan

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"google.golang.org/genai"
	"google.golang.org/genai/interactions/models/interactions"

	"github.com/curioswitch/cookchat/common/config"
	"github.com/curioswitch/cookchat/common/cookchatdb"
	"github.com/curioswitch/cookchat/common/gemini"
)

type streamTransport struct {
	attempts int
	request  []byte
	events   string
}

func (tr *streamTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer func() { _ = req.Body.Close() }()
	data, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, fmt.Errorf("reading chat request: %w", err)
	}
	tr.attempts++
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
	return &Handler{genAI: gemini.NewClient(client, config.Gemini{})}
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
	type schema struct {
		Type       string            `json:"type"`
		Required   []string          `json:"required"`
		Properties map[string]schema `json:"properties"`
		Items      *schema           `json:"items"`
		MinItems   int               `json:"minItems"`
		MaxItems   int               `json:"maxItems"`
	}
	var body struct {
		Model  string            `json:"model"`
		Store  *bool             `json:"store"`
		Stream bool              `json:"stream"`
		Prompt string            `json:"system_instruction"`
		Config map[string]string `json:"generation_config"`
		Tools  []struct {
			Type       string `json:"type"`
			Name       string `json:"name"`
			Parameters schema `json:"parameters"`
		} `json:"tools"`
		Input []struct {
			Type    string              `json:"type"`
			Content []map[string]string `json:"content"`
		} `json:"input"`
	}
	if err := json.Unmarshal(tr.request, &body); err != nil {
		t.Fatal(err)
	}
	if body.Model != "gemini-4-hydrogen" || body.Store == nil || *body.Store || !body.Stream || body.Prompt != "plan meals" ||
		body.Config["thinking_level"] != "low" || body.Config["tool_choice"] != "validated" || len(body.Tools) != 2 ||
		body.Tools[0].Type != "google_search" || body.Tools[1].Type != "function" || body.Tools[1].Name != "submit_plan" {
		t.Fatalf("unexpected chat config: %s", tr.request)
	}
	params := body.Tools[1].Parameters
	days := params.Properties["days"]
	if !slices.Contains(params.Required, "days") || days.Type != "array" || days.MinItems != 1 || days.Items == nil || days.Items.Type != "array" ||
		days.Items.Items == nil ||
		days.Items.MinItems != 3 || days.Items.MaxItems != 3 || !slices.Contains(days.Items.Items.Required, "sourceUrl") ||
		!slices.Contains(days.Items.Items.Required, "steps") {
		t.Errorf("unexpected submit_plan parameters: %s", tr.request)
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
	}{
		{"no output", "data: [DONE]\n\n"},
		{"connection lost", partial},
		{"invalid input", "data: " + `{"event_type":"error","error":{"code":"invalid_request","message":"bad input"}}` + "\n\n"},
		{"no completion", partial + "data: [DONE]\n\n"},
		{"failed status", partial + "data: " + `{"event_type":"interaction.completed","interaction":{"id":"test","status":"failed"}}` + "\n\n"},
		{"error event", partial + "data: " + `{"event_type":"error","error":{"code":"unavailable","message":"busy"}}` + "\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tr := &streamTransport{events: tc.events}
			h := streamHandler(t, tr)
			history := chatHistory([]cookchatdb.ChatMessage{{Role: cookchatdb.ChatRoleUser, Content: "dinner"}}, nil)
			got, err := h.streamPlan(t.Context(), "test", history, func(string) error { return nil })
			if got != nil || err == nil || tr.attempts != 1 {
				t.Fatalf("got %v, %v after %d requests, want failure without restarting the stream", got, err, tr.attempts)
			}
		})
	}
}

func planArguments(t *testing.T, days int) string {
	t.Helper()
	plans := make([][]cookchatdb.RecipeContent, days)
	for i := range plans {
		for _, dish := range []string{"main", "side", "soup"} {
			plans[i] = append(plans[i], cookchatdb.RecipeContent{
				Title:       fmt.Sprintf("%s %d", dish, i+1),
				SourceURL:   fmt.Sprintf("https://example.com/%s/%d", dish, i+1),
				Description: "Dinner", ServingSize: "2",
				Ingredients:           []cookchatdb.RecipeIngredient{{Name: "onion", Quantity: "1"}},
				AdditionalIngredients: []cookchatdb.IngredientSection{},
				Steps:                 []cookchatdb.RecipeStep{{Description: "Chop the onion."}},
			})
		}
	}
	data, err := json.Marshal(map[string]any{"days": plans})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSubmitPlan(t *testing.T) {
	t.Parallel()
	args := planArguments(t, 2)
	call := `{"type":"function_call","id":"plan1","name":"submit_plan","arguments":` + args + `}`
	start := "data: " + `{"event_type":"step.start","index":2,"step":` + call + `}` + "\n\n"
	const stop = "data: " + `{"event_type":"step.stop","index":2}` + "\n\n"
	const done = "data: " + `{"event_type":"interaction.completed","interaction":{"id":"test","status":"requires_action"}}` + "\n\n"
	snapshot := "data: " + `{"event_type":"interaction.completed","interaction":{"id":"test","status":"completed","steps":[` + call + `]}}` + "\n\n"
	const search = `data: {"event_type":"step.start","index":0,"step":{"type":"google_search_call","id":"search","arguments":{"queries":["soup"]}}}

data: {"event_type":"step.stop","index":0}

data: {"event_type":"step.start","index":1,"step":{"type":"google_search_result","call_id":"search","result":[]}}

data: {"event_type":"step.stop","index":1}

`
	const fragment = "data: " + `{"event_type":"step.delta","index":2,"delta":{"type":"arguments_delta","arguments":%q}}` + "\n\n"
	deltas := strings.Replace(start, args, "{}", 1) + fmt.Sprintf(fragment, args[:23]) + fmt.Sprintf(fragment, args[23:])
	for _, tc := range []struct{ name, events string }{
		{"search then call", search + start + stop + done},
		{"argument deltas", deltas + stop + done},
		{"completion snapshot", snapshot},
		{"same call echoed in snapshot", start + stop + snapshot},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := streamHandler(t, &streamTransport{events: tc.events + "data: [DONE]\n\n"})
			got, err := h.streamPlan(t.Context(), "plan", chatHistory([]cookchatdb.ChatMessage{{Role: cookchatdb.ChatRoleUser, Content: "Yes"}}, nil), func(text string) error {
				t.Fatalf("published tool content: %q", text)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if got.text != "" || len(got.days) != 2 || len(got.days[0]) != 3 || got.days[0][0].Title != "main 1" || got.days[1][2].Title != "soup 2" || got.days[1][1].SourceURL != "https://example.com/side/2" {
				t.Fatalf("unexpected submission: %+v", got)
			}
		})
	}
}

func TestInvalidSubmission(t *testing.T) {
	t.Parallel()
	args := planArguments(t, 2)
	start := "data: " + `{"event_type":"step.start","index":1,"step":{"type":"function_call","id":"one","name":"submit_plan","arguments":` + args + `}}` + "\n\n"
	const done = "data: " + `{"event_type":"interaction.completed","interaction":{"id":"test","status":"requires_action"}}` + "\n\n"
	empty := strings.Replace(start, args, "{}", 1)
	for _, tc := range []struct{ name, events string }{
		{"missing call", done},
		{"unexpected function", strings.Replace(start, "submit_plan", "delete_plan", 1) + done},
		{"two calls", start + strings.Replace(start, "one", "two", 1) + done},
		{"missing days", empty + done},
		{"empty days", strings.Replace(start, args, `{"days":[]}`, 1) + done},
		{"wrong shape", strings.Replace(start, args, `{"days":[{}]}`, 1) + done},
		{"wrong recipe count", strings.Replace(start, args, `{"days":[[]]}`, 1) + done},
		{"invalid last URL", strings.Replace(start, "https://example.com/soup/2", "invalid", 1) + done},
		{"empty title", strings.Replace(start, "soup 2", "", 1) + done},
		{"malformed arguments", empty + "data: " + `{"event_type":"step.delta","index":1,"delta":{"type":"arguments_delta","arguments":"{"}}` + "\n\n" + done},
		{"disconnected", start},
		{"incomplete", start + strings.Replace(done, "requires_action", "incomplete", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := streamHandler(t, &streamTransport{events: tc.events})
			got, err := h.streamPlan(t.Context(), "plan", chatHistory([]cookchatdb.ChatMessage{{Role: cookchatdb.ChatRoleUser, Content: "Yes"}}, nil), func(text string) error {
				t.Fatalf("published tool content: %q", text)
				return nil
			})
			if got != nil || err == nil {
				t.Fatalf("unexpected generation: %v, %v", got, err)
			}
		})
	}
}
