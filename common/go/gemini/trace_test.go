// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package gemini

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/genai"
	"google.golang.org/genai/interactions/models/interactions"
)

// These tests run serially because they install a process-wide tracer provider.
func recordSpans(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	recorder := tracetest.NewSpanRecorder()
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	t.Cleanup(func() { otel.SetTracerProvider(previous) })
	return recorder
}

func checkSpan(t *testing.T, recorder *tracetest.SpanRecorder, status codes.Code, want map[string]any) sdktrace.ReadOnlySpan {
	t.Helper()
	spans := recorder.Ended()
	if len(spans) != 1 {
		t.Fatalf("got %d ended spans, want one", len(spans))
	}
	span := spans[0]
	if span.SpanKind() != trace.SpanKindClient || span.Status().Code != status || span.Status().Description != "" || len(span.Events()) != 0 {
		t.Fatalf("unexpected span kind, status or events: %v %+v %+v", span.SpanKind(), span.Status(), span.Events())
	}
	// Check the full set so prompts, outputs and error details can't slip through.
	got := map[string]any{}
	for _, attr := range span.Attributes() {
		got[string(attr.Key)] = attr.Value.AsInterface()
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got attributes %v, want %v", got, want)
	}
	return span
}

func TestTraceJSON(t *testing.T) {
	recorder := recordSpans(t)
	ctx, parent := otel.Tracer("test").Start(t.Context(), "request")
	defer parent.End()
	client := testClient(t, genai.BackendGeminiAPI, func(*http.Request) *http.Response {
		return response(200, `{"model":"served-model","status":"completed","usage":{"total_input_tokens":23,"total_output_tokens":9,"total_thought_tokens":4,"total_cached_tokens":0},"steps":[{"type":"model_output","content":[{"type":"text","text":"[1,2]"}]}]}`)
	})
	if _, err := GenerateJSON[[]int](ctx, client, "private prompt", nil, "private input"); err != nil {
		t.Fatal(err)
	}
	span := checkSpan(t, recorder, codes.Unset, map[string]any{
		"gen_ai.operation.name":                "generate_content",
		"gen_ai.provider.name":                 "gcp.gemini",
		"gen_ai.request.model":                 "gemini-4-hydrogen",
		"gen_ai.request.stream":                false,
		"gen_ai.response.model":                "served-model",
		"gen_ai.usage.input_tokens":            int64(23),
		"gen_ai.usage.output_tokens":           int64(9),
		"gen_ai.usage.reasoning.output_tokens": int64(4),
		"gen_ai.usage.cache_read.input_tokens": int64(0),
	})
	if span.Name() != "generate_content gemini-4-hydrogen" || !span.Parent().Equal(parent.SpanContext()) {
		t.Errorf("unexpected span %q with parent %v", span.Name(), span.Parent())
	}
}

func TestTraceImageError(t *testing.T) {
	recorder := recordSpans(t)
	client := testClient(t, genai.BackendVertexAI, func(*http.Request) *http.Response {
		return response(400, `{"error":{"code":"invalid_request","message":"private request data"}}`)
	})
	if _, err := GenerateImage(t.Context(), client, "private prompt", "private input"); err == nil {
		t.Fatal("expected an error")
	}
	checkSpan(t, recorder, codes.Error, map[string]any{
		"gen_ai.operation.name":     "generate_content",
		"gen_ai.provider.name":      "gcp.vertex_ai",
		"gen_ai.request.model":      "gemini-nano-banana-3",
		"gen_ai.request.stream":     false,
		"http.response.status_code": int64(400),
		"error.type":                "400",
	})
}

func TestTraceStream(t *testing.T) {
	recorder := recordSpans(t)
	synctest.Test(t, func(t *testing.T) {
		client := testClient(t, genai.BackendGeminiAPI, func(*http.Request) *http.Response {
			res := response(200, `data: {"event_type":"interaction.created","interaction":{"id":"test","model":"served-model","status":"in_progress"}}

data: {"event_type":"step.delta","index":0,"delta":{"type":"text","text":""}}

data: {"event_type":"step.delta","index":0,"delta":{"type":"text","text":"private output"}}

data: {"event_type":"step.delta","index":0,"delta":{"type":"text","text":"more output"}}

data: {"event_type":"interaction.completed","interaction":{"id":"test","status":"completed","usage":{"total_output_tokens":2}}}

`)
			res.Header.Set("Content-Type", "text/event-stream")
			return res
		})
		stream, err := StartStream(t.Context(), client, interactions.CreateModelInteraction{Model: interactions.ModelGemini4Hydrogen})
		if err != nil {
			t.Fatal(err)
		}
		for stream.Next() {
			if len(recorder.Ended()) != 0 {
				t.Fatal("span ended while still consuming the stream")
			}
			if stream.Value().GetDataInteractionCompleted() != nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		stream.Close(stream.Err())
		span := checkSpan(t, recorder, codes.Unset, map[string]any{
			"gen_ai.operation.name":               "generate_content",
			"gen_ai.provider.name":                "gcp.gemini",
			"gen_ai.request.model":                "gemini-4-hydrogen",
			"gen_ai.request.stream":               true,
			"gen_ai.response.model":               "served-model",
			"gen_ai.response.time_to_first_chunk": 0.2,
			"gen_ai.usage.output_tokens":          int64(2),
		})
		if span.Name() != "generate_content gemini-4-hydrogen" || span.EndTime().Sub(span.StartTime()) != 400*time.Millisecond {
			t.Errorf("unexpected span %q with duration %v", span.Name(), span.EndTime().Sub(span.StartTime()))
		}
	})
}

func TestTraceStreamEarlyExit(t *testing.T) {
	recorder := recordSpans(t)
	client := testClient(t, genai.BackendGeminiAPI, func(*http.Request) *http.Response {
		res := response(200, "data: [DONE]\n\n")
		res.Header.Set("Content-Type", "text/event-stream")
		return res
	})
	stream, err := StartStream(t.Context(), client, interactions.CreateModelInteraction{Model: interactions.ModelGemini4Hydrogen})
	if err != nil {
		t.Fatal(err)
	}
	stream.Close(fmt.Errorf("private error: %w", context.Canceled))
	checkSpan(t, recorder, codes.Error, map[string]any{
		"gen_ai.operation.name": "generate_content",
		"gen_ai.provider.name":  "gcp.gemini",
		"gen_ai.request.model":  "gemini-4-hydrogen",
		"gen_ai.request.stream": true,
		"error.type":            "canceled",
	})
}
