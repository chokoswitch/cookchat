// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package gemini

import (
	"context"
	"encoding/json"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/genai/interactions/models/interactions"
)

const inferenceEvent = "gen_ai.client.inference.operation.details"

type message struct {
	Role         string `json:"role"`
	Parts        []part `json:"parts"`
	FinishReason string `json:"finish_reason,omitempty"`
}

type part struct {
	Type      string `json:"type"`
	Content   string `json:"content,omitempty"`
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments any    `json:"arguments,omitempty"`
}

func textPart(text string) part {
	return part{Type: "text", Content: text}
}

// Only copy visible text. In particular, never serialize the SDK's raw steps,
// which can include inline images, reasoning, and thought signatures.
func inputMessages(input *interactions.InteractionsInput) []message {
	if input == nil {
		return nil
	}
	var messages []message
	add := func(role string, content []interactions.Content) {
		var parts []part
		for _, c := range content {
			switch {
			case c.TextContent != nil:
				parts = append(parts, textPart(c.TextContent.Text))
			case c.ImageContent != nil:
				parts = append(parts, textPart("[image omitted]"))
			}
		}
		if len(parts) != 0 {
			messages = append(messages, message{Role: role, Parts: parts})
		}
	}
	if input.Str != nil {
		return []message{{Role: "user", Parts: []part{textPart(*input.Str)}}}
	}
	add("user", input.ArrayOfContent)
	for _, step := range input.ArrayOfStep {
		add("user", step.UserInputStep.GetContent())
		add("assistant", step.ModelOutputStep.GetContent())
	}
	return messages
}

// RecordOutput uses the caller's assembled result so the event includes tool
// arguments whether they arrived as deltas or in the final snapshot.
func (s *Stream) RecordOutput(ctx context.Context, text string, call *interactions.FunctionCallStep, arguments string) {
	recordOutput(trace.ContextWithSpan(ctx, s.span), s.logger, &s.request, text, call, arguments)
}

func recordOutput(ctx context.Context, logger log.Logger, request *interactions.CreateModelInteraction, text string, call *interactions.FunctionCallStep, arguments string) {
	if logger == nil || !trace.SpanContextFromContext(ctx).IsSampled() {
		return
	}
	if !logger.Enabled(ctx, log.EnabledParameters{EventName: inferenceEvent}) {
		return
	}

	output := message{Role: "assistant", FinishReason: "stop"}
	if text != "" {
		output.Parts = append(output.Parts, textPart(text))
	}
	if call != nil {
		tool := part{Type: "tool_call", ID: call.ID, Name: call.Name, Arguments: call.Arguments}
		if arguments != "" {
			tool.Arguments = json.RawMessage(arguments)
		}
		output.Parts = append(output.Parts, tool)
		output.FinishReason = "tool_call"
	}

	// Trace Explorer reads the GenAI message arrays from jsonPayload. Keeping
	// them in the body avoids Cloud Logging's 64 KiB per-attribute limit.
	inputs, err := json.Marshal(inputMessages(request.Input))
	if err != nil {
		return
	}
	outputs, err := json.Marshal([]message{output})
	if err != nil {
		return
	}
	body := []attribute.KeyValue{
		attribute.String("gen_ai.input.messages", string(inputs)),
		attribute.String("gen_ai.output.messages", string(outputs)),
	}
	size := len(inputs) + len(outputs)
	if prompt := request.SystemInstruction; prompt != nil {
		instructions, err := json.Marshal([]part{textPart(*prompt)})
		if err != nil {
			return
		}
		body = append(body, attribute.String("gen_ai.system_instructions", string(instructions)))
		size += len(instructions)
	}
	// Reserve space for resource and log metadata within the 256 KiB entry.
	// Trace Explorer only renders the first event, so don't split the message.
	if size > 240<<10 {
		trace.SpanFromContext(ctx).SetAttributes(attribute.Bool("cookchat.gen_ai.content_too_large", true))
		return
	}
	var record log.Record
	record.SetTimestamp(time.Now())
	record.SetEventName(inferenceEvent)
	// The event name selects the log. Trace Explorer also needs the label.
	record.AddAttributes(attribute.String("event.name", inferenceEvent))
	record.SetBody(attribute.MapValue(body...))
	logger.Emit(ctx, record)
}
