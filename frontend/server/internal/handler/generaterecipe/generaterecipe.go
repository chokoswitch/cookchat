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

	"github.com/curioswitch/cookchat/common/gemini"
	"github.com/curioswitch/cookchat/common/protoschema"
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
	data, err := gemini.GenerateJSON[json.RawMessage](ctx, h.genAI, llm.GenerateRecipePrompt(), protoschema.AddRecipeRequest, req.GetPrompt())
	if err != nil {
		return nil, fmt.Errorf("generaterecipe: generating recipe: %w", err)
	}

	addRecipe := &frontendapi.AddRecipeRequest{}
	if err := protojson.Unmarshal(data, addRecipe); err != nil {
		return nil, fmt.Errorf("generaterecipe: decoding generated recipe: %w", err)
	}

	return &frontendapi.GenerateRecipeResponse{
		AddRecipeRequest: addRecipe,
	}, nil
}
