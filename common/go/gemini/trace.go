// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package gemini

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/genai"
	"google.golang.org/genai/interactions/models/apierrors"
	"google.golang.org/genai/interactions/models/interactions"
)

const scopeName = "github.com/curioswitch/cookchat/common/gemini"

func startSpan(ctx context.Context, client *genai.Client, model interactions.Model, streaming bool) (context.Context, trace.Span) {
	provider := "gcp.gemini"
	if client.ClientConfig().Backend == genai.BackendVertexAI {
		provider = "gcp.vertex_ai"
	}
	// Cloud Trace only shows the Input/Output tab for generate_content.
	const operation = "generate_content"
	tracer := otel.Tracer(scopeName)
	return tracer.Start(ctx, operation+" "+string(model), //nolint:spancheck // The caller ends the span after decoding or consuming the stream.
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("gen_ai.operation.name", operation),
			attribute.String("gen_ai.provider.name", provider),
			attribute.String("gen_ai.request.model", string(model)),
			attribute.Bool("gen_ai.request.stream", streaming),
		))
}

func recordResponse[M ~string](span trace.Span, model *M, usage *interactions.Usage) {
	if !span.IsRecording() {
		return
	}
	if model != nil && *model != "" {
		span.SetAttributes(attribute.String("gen_ai.response.model", string(*model)))
	}
	if usage == nil {
		return
	}
	tokens := func(key string, count *int) {
		if count != nil {
			span.SetAttributes(attribute.Int(key, *count))
		}
	}
	tokens("gen_ai.usage.input_tokens", usage.TotalInputTokens)
	tokens("gen_ai.usage.output_tokens", usage.TotalOutputTokens)
	tokens("gen_ai.usage.reasoning.output_tokens", usage.TotalThoughtTokens)
	tokens("gen_ai.usage.cache_read.input_tokens", usage.TotalCachedTokens)
}

func (s *Stream) recordEvent(event *interactions.InteractionSSEStreamEvent) {
	if !s.start.IsZero() && hasOutput(event) {
		s.span.SetAttributes(attribute.Float64("gen_ai.response.time_to_first_chunk", time.Since(s.start).Seconds()))
		s.start = time.Time{}
	}
	// The final event can omit fields already sent during the interaction.
	if created := event.GetDataInteractionCreated(); created != nil {
		recordResponse(s.span, created.Interaction.Model, created.Interaction.Usage)
	} else if update := event.GetDataInteractionStatusUpdate(); update != nil {
		recordResponse[string](s.span, nil, update.Usage)
	} else if done := event.GetDataInteractionCompleted(); done != nil {
		recordResponse(s.span, done.Interaction.Model, done.Interaction.Usage)
	}
}

// Ignore lifecycle events, empty deltas and signatures when timing the first chunk.
func hasOutput(event *interactions.InteractionSSEStreamEvent) bool {
	if start := event.GetDataStepStart(); start != nil {
		return start.GetStepFunctionCall().GetName() != "" || start.GetStepGoogleSearchCall() != nil
	}
	if delta := event.GetDataStepDelta(); delta != nil {
		args := delta.GetDeltaArgumentsDelta().GetArguments()
		return delta.GetDeltaText().GetText() != "" || (args != nil && *args != "") ||
			delta.GetDeltaThoughtSummary().GetContentText().GetText() != "" ||
			len(delta.GetDeltaGoogleSearchCall().GetArguments().Queries) != 0
	}
	return false
}

func endSpan(span trace.Span, err error) {
	if err != nil && span.IsRecording() {
		// SDK errors can contain entire response bodies. Never export error messages.
		span.SetStatus(codes.Error, "")
		status := httpStatus(err)
		var kind string
		switch {
		case status != 0:
			span.SetAttributes(attribute.Int("http.response.status_code", status))
			kind = strconv.Itoa(status)
		case errors.Is(err, context.Canceled):
			kind = "canceled"
		case errors.Is(err, context.DeadlineExceeded):
			kind = "timeout"
		case errors.Is(err, ErrNoImage):
			kind = "no_image"
		default:
			for cause := errors.Unwrap(err); cause != nil; cause = errors.Unwrap(cause) {
				err = cause
			}
			kind = fmt.Sprintf("%T", err)
		}
		span.SetAttributes(attribute.String("error.type", kind))
	}
	span.End()
}

func httpStatus(err error) int {
	if e, ok := errors.AsType[*apierrors.CreateInteractionClientError](err); ok && e.HTTPMeta.Response != nil {
		return e.HTTPMeta.Response.StatusCode
	}
	if e, ok := errors.AsType[*apierrors.CreateInteractionServerError](err); ok && e.HTTPMeta.Response != nil {
		return e.HTTPMeta.Response.StatusCode
	}
	if e, ok := errors.AsType[*apierrors.APIError](err); ok {
		return e.StatusCode
	}
	return 0
}
