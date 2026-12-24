// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package generaterecipe

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"google.golang.org/genai"
	"google.golang.org/protobuf/proto"

	"github.com/curioswitch/cookchat/common/config"
	"github.com/curioswitch/cookchat/common/gemini"
	frontendapi "github.com/curioswitch/cookchat/frontend/api/go"
)

type recipeTransport struct{}

func (recipeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer func() { _ = req.Body.Close() }()
	const recipe = `{
		"title": "Soup", "description": "Quick soup", "servingSize": "2",
		"ingredients": [{"name": "stock", "quantity": "500 ml"}],
		"additionalIngredients": [{"title": "Garnish", "ingredients": [{"name": "parsley", "quantity": "1 tsp"}]}],
		"steps": [{"description": "Simmer."}]
	}`
	text, err := json.Marshal(recipe)
	if err != nil {
		return nil, fmt.Errorf("encoding recipe: %w", err)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":` + string(text) + `}]}]}`)),
	}, nil
}

func TestGenerateRecipe(t *testing.T) {
	t.Parallel()
	client, err := genai.NewClient(t.Context(), &genai.ClientConfig{
		Backend: genai.BackendGeminiAPI, APIKey: "test", HTTPClient: &http.Client{Transport: recipeTransport{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := NewHandler(gemini.NewClient(client, config.Gemini{}), nil, nil, "").GenerateRecipe(t.Context(), &frontendapi.GenerateRecipeRequest{Prompt: "Soup"})
	if err != nil {
		t.Fatal(err)
	}
	want := &frontendapi.AddRecipeRequest{
		Title: "Soup", Description: "Quick soup", ServingSize: "2",
		Ingredients: []*frontendapi.RecipeIngredient{{Name: "stock", Quantity: "500 ml"}},
		AdditionalIngredients: []*frontendapi.IngredientSection{{
			Title: "Garnish", Ingredients: []*frontendapi.RecipeIngredient{{Name: "parsley", Quantity: "1 tsp"}},
		}},
		Steps: []*frontendapi.AddRecipeRequest_AddRecipeStep{{Description: "Simmer."}},
	}
	if !proto.Equal(got.GetAddRecipeRequest(), want) {
		t.Errorf("got %v, want %v", got.GetAddRecipeRequest(), want)
	}
}
