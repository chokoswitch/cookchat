// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

// Package gemini contains CookChat's shared Gemini Interactions calls.
package gemini

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/genai"
	"google.golang.org/genai/interactions/models/interactions"
	"google.golang.org/genai/interactions/models/operations"
	"google.golang.org/genai/interactions/types/stream"

	"github.com/curioswitch/cookchat/common/config"
)

// Client pairs the Gemini SDK with CookChat's inference logging policy.
type Client struct {
	sdk    *genai.Client
	logger log.Logger
}

// NewClient enables inference content logs only when requested by the server.
func NewClient(sdk *genai.Client, conf config.Gemini) *Client {
	client := &Client{sdk: sdk}
	if conf.CaptureContent {
		client.logger = otel.Logger(scopeName)
	}
	return client
}

// create keeps history in CookChat and lets the SDK retry individual requests.
func create(ctx context.Context, client *Client, request interactions.CreateModelInteraction) (*operations.CreateInteractionResponse, error) {
	request.Store = new(false)
	res, err := client.sdk.Interactions.Create(ctx, operations.CreateInteractionRequest{
		Body: operations.NewCreateInteractionRequestBody(request),
	})
	if err != nil {
		return nil, fmt.Errorf("gemini: creating %s interaction: %w", request.Model, err)
	}
	return res, nil
}

func generate(ctx context.Context, client *Client, request interactions.CreateModelInteraction) (*interactions.Interaction, error) {
	res, err := create(ctx, client, request)
	if err != nil {
		return nil, err
	}
	if res.Interaction == nil {
		if stream := res.InteractionSSEStreamEvent; stream != nil {
			_ = stream.Close()
		}
		return nil, errors.New("gemini: missing interaction")
	}
	recordResponse(trace.SpanFromContext(ctx), res.Interaction.Model, res.Interaction.Usage)
	if res.Interaction.Status != interactions.InteractionStatusCompleted {
		for _, failure := range res.Interaction.Errors {
			if failure.Message != nil && *failure.Message != "" {
				return nil, fmt.Errorf("gemini: interaction ended with status %q: %s", res.Interaction.Status, *failure.Message)
			}
		}
		return nil, fmt.Errorf("gemini: interaction ended with status %q", res.Interaction.Status)
	}
	if res.Interaction.OutputImage != nil {
		recordOutput(ctx, client.logger, &request, "[image omitted]", nil, "")
	} else if text := res.Interaction.OutputText; text != nil && *text != "" {
		recordOutput(ctx, client.logger, &request, *text, nil, "")
	}
	return res.Interaction, nil
}

// GenerateJSON sends the inputs as ordered parts of a single user turn.
func GenerateJSON[T any](ctx context.Context, client *Client, prompt string, schema map[string]any, inputs ...string) (_ T, err error) {
	content := make([]interactions.Content, len(inputs))
	for i, text := range inputs {
		content[i] = interactions.NewContent(interactions.TextContent{Text: text})
	}
	format := interactions.NewResponseFormat(interactions.TextResponseFormat{
		MimeType: interactions.TextResponseFormatMimeTypeApplicationJSON.ToPointer(),
		Schema:   schema,
	})
	const model = interactions.ModelGemini4Hydrogen
	ctx, span := startSpan(ctx, client.sdk, model, false)
	defer func() { endSpan(span, err) }()
	res, err := generate(ctx, client, interactions.CreateModelInteraction{
		Model:             model,
		SystemInstruction: &prompt,
		Input:             new(interactions.NewInteractionsInput(content)),
		ResponseFormat:    new(interactions.NewCreateModelInteractionResponseFormat(format)),
	})
	var zero T
	if err != nil {
		return zero, err
	}
	if res.OutputText == nil || *res.OutputText == "" {
		return zero, errors.New("gemini: missing JSON output")
	}
	var result *T
	if err := json.Unmarshal([]byte(*res.OutputText), &result); err != nil {
		return zero, fmt.Errorf("gemini: decoding JSON output: %w", err)
	}
	if result == nil {
		return zero, errors.New("gemini: null JSON output")
	}
	return *result, nil
}

// ErrNoImage allows crawlers to keep recipes when the model declines to illustrate them.
var ErrNoImage = errors.New("gemini: no supported image data")

// GenerateImage requests an inline image for CookChat's image writer.
func GenerateImage(ctx context.Context, client *Client, prompt, input string) (_ *genai.Blob, err error) {
	format := interactions.NewResponseFormat(interactions.ImageResponseFormat{
		Delivery: interactions.ImageResponseFormatDeliveryInline.ToPointer(),
		MimeType: interactions.ImageResponseFormatMimeTypeImageJpeg.ToPointer(),
	})
	const model = interactions.ModelGeminiNanoBanana3
	ctx, span := startSpan(ctx, client.sdk, model, false)
	defer func() { endSpan(span, err) }()
	res, err := generate(ctx, client, interactions.CreateModelInteraction{
		Model:             model,
		SystemInstruction: &prompt,
		Input:             new(interactions.NewInteractionsInput(input)),
		ResponseFormat:    new(interactions.NewCreateModelInteractionResponseFormat(format)),
		GenerationConfig:  &interactions.GenerationConfig{ThinkingLevel: interactions.ThinkingLevelMinimal.ToPointer()},
	})
	if err != nil {
		return nil, err
	}
	image := res.OutputImage
	if image == nil || image.MimeType == nil || image.Data == nil || *image.Data == "" {
		return nil, ErrNoImage
	}
	if *image.MimeType != interactions.ImageContentMimeTypeImageJpeg && *image.MimeType != interactions.ImageContentMimeTypeImagePng {
		return nil, ErrNoImage
	}
	data, err := base64.StdEncoding.DecodeString(*image.Data)
	if err != nil {
		return nil, fmt.Errorf("gemini: decoding image: %w", err)
	}
	if len(data) == 0 {
		return nil, ErrNoImage
	}
	return &genai.Blob{MIMEType: string(*image.MimeType), Data: data}, nil
}

// Stream tracks a chat interaction until the caller finishes consuming it.
type Stream struct {
	*stream.EventStream[interactions.InteractionSSEStreamEvent]
	request interactions.CreateModelInteraction
	logger  log.Logger
	span    trace.Span
	start   time.Time
}

// StartStream opens a streaming interaction. Call Close with the final error.
func StartStream(ctx context.Context, client *Client, request interactions.CreateModelInteraction) (*Stream, error) {
	request.Stream = new(true)
	start := time.Now()
	ctx, span := startSpan(ctx, client.sdk, request.Model, true)
	res, err := create(ctx, client, request)
	if err == nil && res.InteractionSSEStreamEvent == nil {
		err = errors.New("gemini: expected an interaction stream")
	}
	if err != nil {
		endSpan(span, err)
		return nil, err
	}
	s := &Stream{EventStream: res.InteractionSSEStreamEvent, span: span, start: start}
	if client.logger != nil {
		s.logger = client.logger
		s.request = request
	}
	return s, nil
}

// Next advances the stream and records metadata before the caller handles the event.
func (s *Stream) Next() bool {
	if !s.EventStream.Next() {
		return false
	}
	if s.span.IsRecording() {
		s.recordEvent(s.Value())
	}
	return true
}

// Close releases the stream and ends the span, including early exits.
func (s *Stream) Close(err error) {
	_ = s.EventStream.Close()
	endSpan(s.span, err)
}
