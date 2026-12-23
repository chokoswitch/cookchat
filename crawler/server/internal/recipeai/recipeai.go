// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

// Package recipeai translates and classifies recipes from Japanese recipe sites.
package recipeai

import (
	"context"
	"encoding/json"
	"fmt"

	"google.golang.org/genai"

	"github.com/curioswitch/cookchat/common/cookchatdb"
	"github.com/curioswitch/cookchat/common/gemini"
	"github.com/curioswitch/cookchat/common/protoschema"
)

type classification struct {
	Type  cookchatdb.RecipeType  `json:"type"`
	Genre cookchatdb.RecipeGenre `json:"genre"`
}

var classificationSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"type": map[string]any{
			"type":        "string",
			"description": "The type of the recipe.",
			"enum":        []cookchatdb.RecipeType{cookchatdb.RecipeTypeUnknown, cookchatdb.RecipeTypeMainDish, cookchatdb.RecipeTypeSideDish, cookchatdb.RecipeTypeSoup},
		},
		"genre": map[string]any{
			"type":        "string",
			"description": "The genre of the recipe.",
			"enum":        []cookchatdb.RecipeGenre{cookchatdb.RecipeGenreUnknown, cookchatdb.RecipeGenreJapanese, cookchatdb.RecipeGenreWestern, cookchatdb.RecipeGenreChinese, cookchatdb.RecipeGenreEthnic},
		},
	},
	"required": []string{"type", "genre"},
}

// TranslateAndClassify fills missing English content and recipe metadata.
func TranslateAndClassify(ctx context.Context, client *genai.Client, recipe *cookchatdb.Recipe) error {
	data, err := json.Marshal(recipe.Content)
	if err != nil {
		return fmt.Errorf("recipeai: encoding recipe: %w", err)
	}
	if recipe.LocalizedContent["en"] == nil {
		english, err := gemini.GenerateJSON[cookchatdb.RecipeContent](ctx, client,
			"Translate the provided recipe from Japanese to English.", protoschema.RecipeContent, string(data))
		if err != nil {
			return fmt.Errorf("recipeai: translating recipe: %w", err)
		}
		if recipe.LocalizedContent == nil {
			recipe.LocalizedContent = make(map[string]*cookchatdb.RecipeContent)
		}
		recipe.LocalizedContent["en"] = &english
	}
	if recipe.Type == "" || recipe.Genre == "" {
		result, err := gemini.GenerateJSON[classification](ctx, client,
			"Classify the type and genre of the recipe. Return unknown for either if low confidence.", classificationSchema, string(data))
		if err != nil {
			return fmt.Errorf("recipeai: classifying recipe: %w", err)
		}
		recipe.Type = result.Type
		recipe.Genre = result.Genre
	}
	return nil
}
