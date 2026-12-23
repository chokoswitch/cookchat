// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package chatplan

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"google.golang.org/genai/interactions/models/interactions"

	"github.com/curioswitch/cookchat/common/cookchatdb"
	"github.com/curioswitch/cookchat/common/gemini"
)

type chatPlanGeneration struct {
	text string
	urls []string
	days [][]cookchatdb.RecipeContent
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

func (h *Handler) streamPlan(ctx context.Context, prompt string, history []interactions.Step, publish func(string) error) (*chatPlanGeneration, error) {
	res, err := gemini.Create(ctx, h.genAI, interactions.CreateModelInteraction{
		Model:             interactions.ModelGemini4Hydrogen,
		SystemInstruction: &prompt,
		Input:             new(interactions.NewInteractionsInput(history)),
		Stream:            new(true),
		GenerationConfig: &interactions.GenerationConfig{
			ThinkingLevel: interactions.ThinkingLevelLow.ToPointer(),
			ToolChoice:    new(interactions.NewToolChoice(interactions.ToolChoiceTypeValidated)),
		},
		Tools: []interactions.Tool{interactions.NewTool(interactions.GoogleSearch{}), submitPlanTool()},
	})
	if err != nil {
		return nil, fmt.Errorf("chatplan: starting plan interaction: %w", err)
	}
	stream := res.InteractionSSEStreamEvent
	if stream == nil {
		return nil, errors.New("chatplan: expected an interaction stream")
	}
	defer func() { _ = stream.Close() }()

	var text strings.Builder
	var plan submission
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
			return nil, fmt.Errorf("chatplan: streaming plan interaction: %s", message)
		}
		if start := event.GetDataStepStart(); start != nil {
			if call := start.GetStepFunctionCall(); call != nil {
				if err := plan.start(call, start.Index); err != nil {
					return nil, err
				}
			}
		}
		if delta := event.GetDataStepDelta(); delta != nil {
			if args := delta.GetDeltaArgumentsDelta(); args != nil {
				if plan.call == nil || plan.index != delta.Index || args.Arguments == nil {
					return nil, errors.New("chatplan: unexpected function arguments")
				}
				plan.arguments.WriteString(*args.Arguments)
			}
			if chunk := delta.GetDeltaText(); chunk != nil && chunk.Text != "" {
				text.WriteString(chunk.Text)
				if err := publish(text.String()); err != nil {
					return nil, err
				}
			}
			if citations := delta.GetDeltaTextAnnotationDelta(); citations != nil {
				addCitations(citations.Annotations)
			}
		}
		if done := event.GetDataInteractionCompleted(); done != nil {
			status := done.Interaction.Status
			if status != interactions.InteractionSseEventInteractionStatusCompleted && status != interactions.InteractionSseEventInteractionStatusRequiresAction {
				return nil, fmt.Errorf("chatplan: interaction ended with status %q", status)
			}
			for _, step := range done.Interaction.Steps {
				if call := step.FunctionCallStep; call != nil {
					if err := plan.snapshot(call); err != nil {
						return nil, err
					}
				}
				for _, part := range step.ModelOutputStep.GetContent() {
					addCitations(part.TextContent.GetAnnotations())
				}
			}
			if plan.call != nil {
				days, err := plan.decode()
				if err != nil {
					return nil, err
				}
				return &chatPlanGeneration{days: days}, nil
			}
			if status == interactions.InteractionSseEventInteractionStatusRequiresAction {
				return nil, errors.New("chatplan: missing function call")
			}
			if strings.TrimSpace(text.String()) == "" {
				return nil, errors.New("chatplan: empty interaction response")
			}
			return &chatPlanGeneration{text: text.String(), urls: slices.Sorted(maps.Keys(urls))}, nil
		}
	}
	if err := stream.Err(); err != nil {
		return nil, fmt.Errorf("chatplan: streaming plan interaction: %w", err)
	}
	return nil, errors.New("chatplan: interaction stream ended without completion")
}
