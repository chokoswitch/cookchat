// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package recipe

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"google.golang.org/genai"

	"github.com/curioswitch/cookchat/common/config"
	"github.com/curioswitch/cookchat/common/cookchatdb"
	"github.com/curioswitch/cookchat/common/gemini"
)

type recipeTransport struct {
	outputs []string
}

func (tr *recipeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer func() { _ = req.Body.Close() }()
	if len(tr.outputs) == 0 {
		return nil, fmt.Errorf("unexpected request to %s", req.URL.Path)
	}
	output, err := json.Marshal(tr.outputs[0])
	if err != nil {
		return nil, fmt.Errorf("encoding interaction output: %w", err)
	}
	tr.outputs = tr.outputs[1:]
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":` + string(output) + `}]}]}`)),
	}, nil
}

func TestPostProcessRecipe(t *testing.T) {
	t.Parallel()
	tr := &recipeTransport{outputs: []string{
		`{"title":"スープ","description":"簡単","steps":[{"description":"煮る"}]}`,
		`{"title":"Soup","description":"Easy","steps":[{"description":"Simmer"}]}`,
		`{"type":"soup","genre":"japanese"}`,
	}}
	client, err := genai.NewClient(t.Context(), &genai.ClientConfig{
		Backend: genai.BackendVertexAI, Project: "test", Location: "global", HTTPClient: &http.Client{Transport: tr},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{genAI: gemini.NewClient(client, config.Gemini{})}
	recipe := &cookchatdb.Recipe{
		ID: "original", SourceID: "source", ImageURL: "main.jpg",
		Content: cookchatdb.RecipeContent{
			Title: "old", ServingSize: "2",
			Steps: []cookchatdb.RecipeStep{{Description: "old", ImageURL: "step.jpg"}},
		},
	}
	if err := h.postProcessRecipe(t.Context(), recipe); err != nil {
		t.Fatal(err)
	}
	if recipe.ID != "original" || recipe.SourceID != "source" || recipe.ImageURL != "main.jpg" ||
		recipe.Content.Title != "スープ" || recipe.Content.Description != "簡単" || recipe.Content.ServingSize != "2" ||
		len(recipe.Content.Steps) != 1 || recipe.Content.Steps[0].Description != "煮る" || recipe.Content.Steps[0].ImageURL != "step.jpg" ||
		len(recipe.StepImageURLs) != 1 || recipe.StepImageURLs[0] != "step.jpg" {
		t.Errorf("unexpected rewrite: %+v", recipe)
	}
	if en := recipe.LocalizedContent["en"]; en == nil || en.Title != "Soup" || recipe.Type != cookchatdb.RecipeTypeSoup || recipe.Genre != cookchatdb.RecipeGenreJapanese {
		t.Errorf("unexpected translation or classification: %+v", recipe)
	}
}
