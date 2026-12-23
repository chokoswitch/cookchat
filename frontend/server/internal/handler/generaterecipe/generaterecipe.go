// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package generaterecipe

import (
	"context"
	"fmt"

	"cloud.google.com/go/firestore"
	"cloud.google.com/go/storage"
	"google.golang.org/genai"

	"github.com/curioswitch/cookchat/common/cookchatdb"
	"github.com/curioswitch/cookchat/common/gemini"
	frontendapi "github.com/curioswitch/cookchat/frontend/api/go"
	"github.com/curioswitch/cookchat/frontend/server/internal/llm"
)

func NewHandler(genAI *genai.Client, store *firestore.Client, storage *storage.Client, publicBucket string) *Handler {
	return &Handler{
		genAI:        genAI,
		store:        store,
		storage:      storage,
		publicBucket: publicBucket,
	}
}

type Handler struct {
	genAI        *genai.Client
	store        *firestore.Client
	storage      *storage.Client
	publicBucket string
}

func (h *Handler) GenerateRecipe(ctx context.Context, req *frontendapi.GenerateRecipeRequest) (*frontendapi.GenerateRecipeResponse, error) {
	recipe, err := gemini.GenerateJSON[cookchatdb.RecipeContent](ctx, h.genAI, llm.GenerateRecipePrompt(), cookchatdb.RecipeContentSchema, req.GetPrompt())
	if err != nil {
		return nil, fmt.Errorf("generaterecipe: generating recipe: %w", err)
	}

	addRecipe := &frontendapi.AddRecipeRequest{
		Title:       recipe.Title,
		Description: recipe.Description,
		ServingSize: recipe.ServingSize,
	}
	addRecipe.Ingredients = make([]*frontendapi.RecipeIngredient, len(recipe.Ingredients))
	for i, ingredient := range recipe.Ingredients {
		addRecipe.Ingredients[i] = &frontendapi.RecipeIngredient{
			Name:     ingredient.Name,
			Quantity: ingredient.Quantity,
		}
	}
	for _, section := range recipe.AdditionalIngredients {
		sectionReq := &frontendapi.IngredientSection{
			Title: section.Title,
		}
		sectionReq.Ingredients = make([]*frontendapi.RecipeIngredient, len(section.Ingredients))
		for i, ingredient := range section.Ingredients {
			sectionReq.Ingredients[i] = &frontendapi.RecipeIngredient{
				Name:     ingredient.Name,
				Quantity: ingredient.Quantity,
			}
		}
		addRecipe.AdditionalIngredients = append(addRecipe.AdditionalIngredients, sectionReq)
	}
	for _, step := range recipe.Steps {
		addRecipe.Steps = append(addRecipe.Steps, &frontendapi.AddRecipeRequest_AddRecipeStep{
			Description: step.Description,
		})
	}

	return &frontendapi.GenerateRecipeResponse{
		AddRecipeRequest: addRecipe,
	}, nil
}
