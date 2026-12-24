// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package gemini

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/log/noop"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/genai"
	"google.golang.org/genai/interactions/models/interactions"

	"github.com/curioswitch/cookchat/common/config"
)

type eventRecorder struct {
	noop.LoggerProvider
	records []log.Record
	span    trace.SpanContext
}

type eventLogger struct {
	noop.Logger
	recorder *eventRecorder
}

func (r *eventRecorder) Logger(string, ...log.LoggerOption) log.Logger {
	return eventLogger{recorder: r}
}

func (eventLogger) Enabled(context.Context, log.EnabledParameters) bool { return true }

func (l eventLogger) Emit(ctx context.Context, record log.Record) {
	l.recorder.records = append(l.recorder.records, record)
	l.recorder.span = trace.SpanContextFromContext(ctx)
}

func recordLogs(t *testing.T) *eventRecorder {
	t.Helper()
	previous := otel.GetLoggerProvider()
	recorder := &eventRecorder{}
	otel.SetLoggerProvider(recorder)
	t.Cleanup(func() { otel.SetLoggerProvider(previous) })
	return recorder
}

func (r *eventRecorder) body(t *testing.T) map[string]string {
	t.Helper()
	if len(r.records) != 1 {
		t.Fatalf("got %d records, want one", len(r.records))
	}
	record := r.records[0]
	if record.EventName() != inferenceEvent || record.Timestamp().IsZero() {
		t.Fatal("missing inference event name or timestamp")
	}
	attrs := map[string]string{}
	record.WalkAttributes(func(kv attribute.KeyValue) bool {
		attrs[string(kv.Key)] = kv.Value.AsString()
		return true
	})
	if attrs["event.name"] != inferenceEvent || attrs["gen_ai.input.messages"] != "" || attrs["gen_ai.output.messages"] != "" {
		t.Fatalf("unexpected log labels %v", attrs)
	}
	fields := map[string]string{}
	for _, field := range record.Body().AsMap() {
		fields[string(field.Key)] = field.Value.AsString()
	}
	return fields
}

func TestGenerateJSONLog(t *testing.T) {
	spans := recordSpans(t)
	logs := recordLogs(t)
	sdk := testSDK(t, genai.BackendGeminiAPI, func(*http.Request) *http.Response {
		return response(200, `{"status":"completed","steps":[{"type":"thought","summary":[{"type":"text","text":"private"}]},{"type":"model_output","content":[{"type":"text","text":"[1]"}]}]}`)
	})
	generate := func(client *Client, input string) {
		t.Helper()
		if _, err := GenerateJSON[[]int](t.Context(), client, "instructions", nil, input, "second"); err != nil {
			t.Fatal(err)
		}
	}
	generate(NewClient(sdk, config.Gemini{}), "disabled")
	if len(logs.records) != 0 {
		t.Fatal("captured messages without opt-in")
	}
	client := NewClient(sdk, config.Gemini{CaptureContent: true})
	large := strings.Repeat("x", 96<<10)
	generate(client, large)
	body := logs.body(t)
	if !logs.span.Equal(spans.Ended()[1].SpanContext()) {
		t.Fatal("wrong inference span")
	}
	if body["gen_ai.system_instructions"] != `[{"type":"text","content":"instructions"}]` ||
		body["gen_ai.input.messages"] != `[{"role":"user","parts":[{"type":"text","content":"`+large+`"},{"type":"text","content":"second"}]}]` ||
		body["gen_ai.output.messages"] != `[{"role":"assistant","parts":[{"type":"text","content":"[1]"}],"finish_reason":"stop"}]` {
		t.Fatal("unexpected structured inference body")
	}
	generate(client, strings.Repeat("x", 256<<10))
	if len(logs.records) != 1 {
		t.Fatal("exported an oversized log")
	}
	for _, a := range spans.Ended()[2].Attributes() {
		if a.Key == "cookchat.gen_ai.content_too_large" && a.Value.AsBool() {
			return
		}
	}
	t.Error("missing size marker")
}

func TestStreamLog(t *testing.T) {
	spans := recordSpans(t)
	sdk := testSDK(t, genai.BackendGeminiAPI, func(*http.Request) *http.Response {
		res := response(200, "data: [DONE]\n\n")
		res.Header.Set("Content-Type", "text/event-stream")
		return res
	})
	for i, args := range []string{"", `{"dish":"streamed"}`} {
		logs := recordLogs(t)
		client := NewClient(sdk, config.Gemini{CaptureContent: true})
		history := []interactions.Step{
			interactions.NewStep(interactions.UserInputStep{Content: []interactions.Content{
				interactions.NewContent(interactions.TextContent{Text: "lunch"}),
				interactions.NewContent(interactions.ImageContent{Data: new("private image")}),
			}}),
			interactions.NewStep(interactions.ModelOutputStep{Content: []interactions.Content{
				interactions.NewContent(interactions.TextContent{Text: "soup"}),
			}}),
		}
		stream, err := StartStream(t.Context(), client, interactions.CreateModelInteraction{
			Model: interactions.ModelGemini4Hydrogen,
			Input: new(interactions.NewInteractionsInput(history)),
		})
		if err != nil {
			t.Fatal(err)
		}
		call := &interactions.FunctionCallStep{ID: "call1", Name: "submit_plan", Arguments: map[string]any{"dish": "snapshot"}}
		stream.RecordOutput(t.Context(), "done", call, args)
		stream.Close(nil)
		if !logs.span.Equal(spans.Ended()[i].SpanContext()) {
			t.Fatal("stream log lost its inference span")
		}
		body := logs.body(t)
		if body["gen_ai.input.messages"] != `[{"role":"user","parts":[{"type":"text","content":"lunch"},{"type":"text","content":"[image omitted]"}]},{"role":"assistant","parts":[{"type":"text","content":"soup"}]}]` {
			t.Error("unexpected history")
		}
		if args == "" {
			args = `{"dish":"snapshot"}`
		}
		want := `[{"role":"assistant","parts":[{"type":"text","content":"done"},{"type":"tool_call","id":"call1","name":"submit_plan","arguments":` + args + `}],"finish_reason":"tool_call"}]`
		if got := body["gen_ai.output.messages"]; got != want || !json.Valid([]byte(got)) {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestImageLog(t *testing.T) {
	recordSpans(t)
	logs := recordLogs(t)
	sdk := testSDK(t, genai.BackendGeminiAPI, func(*http.Request) *http.Response {
		return response(200, `{"status":"completed","steps":[{"type":"model_output","content":[{"type":"image","mime_type":"image/jpeg","data":"YWJj"}]}]}`)
	})
	client := NewClient(sdk, config.Gemini{CaptureContent: true})
	if _, err := GenerateImage(t.Context(), client, "draw", "soup"); err != nil {
		t.Fatal(err)
	}
	body := logs.body(t)
	if body["gen_ai.output.messages"] != `[{"role":"assistant","parts":[{"type":"text","content":"[image omitted]"}],"finish_reason":"stop"}]` {
		t.Fatal("unexpected image log")
	}
}
