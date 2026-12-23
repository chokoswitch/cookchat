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

	"google.golang.org/genai"
	"google.golang.org/genai/interactions/models/apierrors"
	"google.golang.org/genai/interactions/models/interactions"
	"google.golang.org/genai/interactions/models/operations"
	"google.golang.org/genai/interactions/retry"
)

// Create keeps history in CookChat and leaves retries to the calling workflow.
func Create(ctx context.Context, client *genai.Client, request interactions.CreateModelInteraction) (*operations.CreateInteractionResponse, error) {
	request.Store = new(false)
	res, err := client.Interactions.Create(ctx, operations.CreateInteractionRequest{
		Body: operations.NewCreateInteractionRequestBody(request),
	}, operations.WithRetries(retry.Config{Strategy: "none"}))
	if err != nil {
		return nil, fmt.Errorf("gemini: creating %s interaction: %w", request.Model, err)
	}
	return res, nil
}

// StatusCode returns the HTTP status for an Interactions error, or zero for a transport error.
func StatusCode(err error) int {
	if e, ok := errors.AsType[*apierrors.CreateInteractionClientError](err); ok && e.HTTPMeta.Response != nil {
		return e.HTTPMeta.Response.StatusCode
	}
	if e, ok := errors.AsType[*apierrors.CreateInteractionServerError](err); ok && e.HTTPMeta.Response != nil {
		return e.HTTPMeta.Response.StatusCode
	}
	if e, ok := errors.AsType[*apierrors.APIError](err); ok {
		return e.StatusCode
	}
	if e, ok := errors.AsType[*apierrors.ResponseValidationError](err); ok {
		return e.StatusCode
	}
	return 0
}

func generate(ctx context.Context, client *genai.Client, request interactions.CreateModelInteraction) (*interactions.Interaction, error) {
	res, err := Create(ctx, client, request)
	if err != nil {
		return nil, err
	}
	if res.Interaction == nil {
		if stream := res.InteractionSSEStreamEvent; stream != nil {
			_ = stream.Close()
		}
		return nil, errors.New("gemini: missing interaction")
	}
	if res.Interaction.Status != interactions.InteractionStatusCompleted {
		for _, failure := range res.Interaction.Errors {
			if failure.Message != nil && *failure.Message != "" {
				return nil, fmt.Errorf("gemini: interaction ended with status %q: %s", res.Interaction.Status, *failure.Message)
			}
		}
		return nil, fmt.Errorf("gemini: interaction ended with status %q", res.Interaction.Status)
	}
	return res.Interaction, nil
}

// GenerateJSON sends the inputs as ordered parts of a single user turn.
func GenerateJSON[T any](ctx context.Context, client *genai.Client, prompt string, schema map[string]any, inputs ...string) (T, error) {
	content := make([]interactions.Content, len(inputs))
	for i, text := range inputs {
		content[i] = interactions.NewContent(interactions.TextContent{Text: text})
	}
	format := interactions.NewResponseFormat(interactions.TextResponseFormat{
		MimeType: interactions.TextResponseFormatMimeTypeApplicationJSON.ToPointer(),
		Schema:   schema,
	})
	res, err := generate(ctx, client, interactions.CreateModelInteraction{
		Model:             interactions.ModelGemini4Hydrogen,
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
func GenerateImage(ctx context.Context, client *genai.Client, prompt, input string) (*genai.Blob, error) {
	format := interactions.NewResponseFormat(interactions.ImageResponseFormat{
		Delivery: interactions.ImageResponseFormatDeliveryInline.ToPointer(),
		MimeType: interactions.ImageResponseFormatMimeTypeImageJpeg.ToPointer(),
	})
	res, err := generate(ctx, client, interactions.CreateModelInteraction{
		Model:             interactions.ModelGeminiNanoBanana3,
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
