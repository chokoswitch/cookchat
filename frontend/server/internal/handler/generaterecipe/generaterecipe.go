// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package generaterecipe

import (
	"context"
	"encoding/json"
	"fmt"

	"cloud.google.com/go/firestore"
	"cloud.google.com/go/storage"
	"google.golang.org/genai"
	"google.golang.org/protobuf/encoding/protojson"

<<<<<<< Updated upstream
	"github.com/curioswitch/cookchat/common/cookchatdb"
=======
	"github.com/curioswitch/cookchat/common/gemini"
	"github.com/curioswitch/cookchat/common/protoschema"
>>>>>>> Stashed changes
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
<<<<<<< Updated upstream
	res, err := h.genAI.Models.GenerateContent(ctx, "gemini-4-hydrogen", []*genai.Content{
		genai.NewContentFromText(req.GetPrompt(), genai.RoleUser),
	}, &genai.GenerateContentConfig{
		SystemInstruction: genai.NewContentFromText(llm.GenerateRecipePrompt(), genai.RoleModel),
		ResponseMIMEType:  "application/json",
		ResponseSchema:    cookchatdb.RecipeContentSchema,
	})
=======
	data, err := gemini.GenerateJSON[json.RawMessage](ctx, h.genAI, llm.GenerateRecipePrompt(), protoschema.AddRecipeRequest, req.GetPrompt())
>>>>>>> Stashed changes
	if err != nil {
		return nil, fmt.Errorf("generaterecipe: generating content: %w", err)
	}
	if len(res.Candidates) != 1 || len(res.Candidates[0].Content.Parts) != 1 || res.Candidates[0].Content.Parts[0].Text == "" {
		return nil, fmt.Errorf("generaterecipe: unexpected response from generate ai: %v", res)
	}
	text := res.Candidates[0].Content.Parts[0].Text
	var recipe cookchatdb.RecipeContent
	if err := json.Unmarshal([]byte(text), &recipe); err != nil {
		return nil, fmt.Errorf("generaterecipe: failed to unmarshal content: %w", err)
	}

	addRecipe := &frontendapi.AddRecipeRequest{}
	if err := protojson.Unmarshal(data, addRecipe); err != nil {
		return nil, fmt.Errorf("generaterecipe: decoding generated recipe: %w", err)
	}

	return &frontendapi.GenerateRecipeResponse{
		AddRecipeRequest: addRecipe,
	}, nil
}
