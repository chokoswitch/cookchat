// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package chatplan

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/cenkalti/backoff/v7"
	"google.golang.org/genai/interactions/models/interactions"

	"github.com/curioswitch/cookchat/common/cookchatdb"
	"github.com/curioswitch/cookchat/common/gemini"
)

type chatPlanGeneration struct {
	text string
	urls []string
}

func chatHistory(messages []cookchatdb.ChatMessage, attachment *interactions.ImageContent) []interactions.Step {
	history := make([]interactions.Step, len(messages))
	for i, message := range messages {
		content := []interactions.Content{interactions.NewContent(interactions.TextContent{Text: message.Content})}
		if message.Role == cookchatdb.ChatRoleAssistant {
			history[i] = interactions.NewStep(interactions.ModelOutputStep{Content: content})
			continue
		}
		if i == len(messages)-1 && attachment != nil {
			content = append(content, interactions.NewContent(*attachment))
		}
		history[i] = interactions.NewStep(interactions.UserInputStep{Content: content})
	}
	return history
}

func streamGenerationError(err error, receivedText bool) error {
	err = fmt.Errorf("chatplan: streaming plan interaction: %w", err)
	code := gemini.StatusCode(err)
	if receivedText || (code >= 400 && code < 500 && code != http.StatusRequestTimeout && code != http.StatusTooManyRequests) {
		// Retrying an invalid request cannot succeed. Retrying after publishing text
		// would replace the answer the user is already reading.
		return backoff.Permanent(err)
	}
	return err
}

func (h *Handler) streamPlan(ctx context.Context, prompt string, history []interactions.Step, publish func(string) error) (*chatPlanGeneration, error) {
	res, err := gemini.Create(ctx, h.genAI, interactions.CreateModelInteraction{
		Model:             interactions.ModelGemini4Hydrogen,
		SystemInstruction: &prompt,
		Input:             new(interactions.NewInteractionsInput(history)),
		Stream:            new(true),
		GenerationConfig:  &interactions.GenerationConfig{ThinkingLevel: interactions.ThinkingLevelLow.ToPointer()},
		Tools:             []interactions.Tool{interactions.NewTool(interactions.GoogleSearch{})},
	})
	if err != nil {
		return nil, streamGenerationError(err, false)
	}
	stream := res.InteractionSSEStreamEvent
	if stream == nil {
		return nil, errors.New("chatplan: expected an interaction stream")
	}
	defer func() { _ = stream.Close() }()

	var text strings.Builder
	urls := make(map[string]struct{})
	addCitations := func(annotations []interactions.Annotation) {
		for _, annotation := range annotations {
			if c := annotation.URLCitation; c != nil && c.URL != nil && *c.URL != "" {
				urls[*c.URL] = struct{}{}
			}
		}
	}
	for stream.Next() {
		event := stream.Value()
		if failure := event.GetDataError(); failure != nil {
			message := "interaction failed"
			if msg := failure.Error.GetMessage(); msg != nil && *msg != "" {
				message = *msg
			}
			err := streamGenerationError(errors.New(message), text.Len() > 0)
			if code := failure.Error.GetCode(); code != nil && *code == "invalid_request" {
				return nil, backoff.Permanent(err)
			}
			return nil, err
		}
		if delta := event.GetDataStepDelta(); delta != nil {
			if chunk := delta.GetDeltaText(); chunk != nil && chunk.Text != "" {
				text.WriteString(chunk.Text)
				if err := publish(text.String()); err != nil {
					return nil, backoff.Permanent(err)
				}
			}
			if citations := delta.GetDeltaTextAnnotationDelta(); citations != nil {
				addCitations(citations.Annotations)
			}
		}
		if done := event.GetDataInteractionCompleted(); done != nil {
			if status := done.Interaction.Status; status != interactions.InteractionSseEventInteractionStatusCompleted {
				return nil, streamGenerationError(fmt.Errorf("interaction ended with status %q", status), text.Len() > 0)
			}
			for _, step := range done.Interaction.Steps {
				for _, part := range step.ModelOutputStep.GetContent() {
					addCitations(part.TextContent.GetAnnotations())
				}
			}
			if text.Len() == 0 {
				return nil, errors.New("chatplan: empty interaction response")
			}
			return &chatPlanGeneration{text: text.String(), urls: slices.Sorted(maps.Keys(urls))}, nil
		}
	}
	if err := stream.Err(); err != nil {
		return nil, streamGenerationError(err, text.Len() > 0)
	}
	return nil, streamGenerationError(errors.New("interaction stream ended without completion"), text.Len() > 0)
}
