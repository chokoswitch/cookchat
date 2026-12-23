// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package chatplan

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"google.golang.org/genai/interactions/models/interactions"

	"github.com/curioswitch/cookchat/common/cookchatdb"
)

const (
	submitPlanName = "submit_plan"
	recipesPerDay  = 3
)

func submitPlanTool() interactions.Tool {
	// Chat plans require sourced recipes. Other generation paths can create original recipes.
	recipe := maps.Clone(cookchatdb.RecipeContentSchema)
	required, _ := recipe["required"].([]string)
	recipe["required"] = slices.Concat(required, []string{"sourceUrl"})
	return interactions.NewTool(interactions.Function{
		Name:        new(submitPlanName),
		Description: new("Submit the complete meal plan once the user has approved the recipes for every day."),
		Parameters: map[string]any{
			"type":     "object",
			"required": []string{"days"},
			"properties": map[string]any{
				"days": map[string]any{
					"type":        "array",
					"description": "All approved days in chronological order.",
					"minItems":    1,
					"items": map[string]any{
						"type":        "array",
						"description": "Three complete sourced recipes in order: main dish, side dish, soup.",
						"minItems":    recipesPerDay,
						"maxItems":    recipesPerDay,
						"items":       recipe,
					},
				},
			},
		},
	})
}

// A submission is terminal. Collect its arguments without publishing them as chat
// text or writing any recipes until the entire interaction has succeeded.
type submission struct {
	call      *interactions.FunctionCallStep
	index     int
	arguments strings.Builder
}

func (s *submission) start(call *interactions.FunctionCallStep, index int) error {
	if call.Name != submitPlanName {
		return fmt.Errorf("chatplan: unexpected function %q", call.Name)
	}
	if s.call != nil {
		return errors.New("chatplan: multiple submit_plan calls")
	}
	s.call = call
	s.index = index
	return nil
}

// The final snapshot may contain a call already received as a streamed step.
func (s *submission) snapshot(call *interactions.FunctionCallStep) error {
	if s.call == nil {
		return s.start(call, -1)
	}
	if call.ID == "" || call.ID != s.call.ID || call.Name != s.call.Name {
		return errors.New("chatplan: multiple submit_plan calls")
	}
	if len(s.call.Arguments) == 0 {
		s.call = call
	}
	return nil
}

func (s *submission) decode() ([][]cookchatdb.RecipeContent, error) {
	var args []byte
	if s.arguments.Len() > 0 {
		args = []byte(s.arguments.String())
	} else {
		var err error
		args, err = json.Marshal(s.call.Arguments)
		if err != nil {
			return nil, fmt.Errorf("chatplan: encoding submit_plan arguments: %w", err)
		}
	}

	var plan struct {
		Days [][]cookchatdb.RecipeContent `json:"days"`
	}
	if err := json.Unmarshal(args, &plan); err != nil {
		return nil, fmt.Errorf("chatplan: decoding submit_plan arguments: %w", err)
	}
	if len(plan.Days) == 0 {
		return nil, errors.New("chatplan: submit_plan requires at least one day")
	}
	for i, day := range plan.Days {
		if len(day) != recipesPerDay {
			return nil, fmt.Errorf("chatplan: day %d has %d recipes, want %d", i+1, len(day), recipesPerDay)
		}
		for j, recipe := range day {
			source, err := url.Parse(recipe.SourceURL)
			if err != nil || source.Hostname() == "" || (source.Scheme != "https" && source.Scheme != "http") {
				return nil, fmt.Errorf("chatplan: day %d recipe %d has no valid source URL", i+1, j+1)
			}
			if strings.TrimSpace(recipe.Title) == "" || len(recipe.Steps) == 0 || (len(recipe.Ingredients) == 0 && len(recipe.AdditionalIngredients) == 0) {
				return nil, fmt.Errorf("chatplan: day %d recipe %d is incomplete", i+1, j+1)
			}
		}
	}
	return plan.Days, nil
}
