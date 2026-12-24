// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package startchat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"cloud.google.com/go/firestore"
	"connectrpc.com/connect/v2"
	"github.com/curioswitch/go-usegcp/middleware/firebaseauth"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/realtime"
	"google.golang.org/api/iterator"
	"google.golang.org/genai"

	"github.com/curioswitch/cookchat/common/cookchatdb"
	frontendapi "github.com/curioswitch/cookchat/frontend/api/go"
	"github.com/curioswitch/cookchat/frontend/server/internal/auth"
	"github.com/curioswitch/cookchat/frontend/server/internal/i18n"
	"github.com/curioswitch/cookchat/frontend/server/internal/llm"
)

const navigateToIngredientsDescription = "Scroll to the ingredient list. Call before responding to every request to see, return to, or hear the list, even if it is already visible."

// NewHandler returns a Handler.
func NewHandler(genAI *genai.Client, openai *openai.Client, store *firestore.Client) *Handler {
	return &Handler{
		genAI:  genAI,
		openai: openai,
		store:  store,
	}
}

// Handler starts a new chat.
type Handler struct {
	genAI  *genai.Client
	openai *openai.Client
	store  *firestore.Client
}

func (h *Handler) StartChat(ctx context.Context, req *frontendapi.StartChatRequest) (*frontendapi.StartChatResponse, error) {
	userID := firebaseauth.TokenFromContext(ctx).UID
	language := i18n.UserLanguage(ctx)

	prompt := ""
	recipePrompt := ""

	if r := req.GetRecipeText(); r != "" {
		prompt = llm.RecipeChatPrompt(ctx, r)
		recipePrompt = "The recipe is as follows:\n" + r
	} else if rid := req.GetRecipeId(); rid != "" {
		recipeDoc, err := h.store.Collection("recipes").Where("id", "==", rid).Limit(1).Documents(ctx).Next()
		if err != nil {
			if errors.Is(err, iterator.Done) {
				return nil, connect.NewError(connect.CodeNotFound, "chat: recipe not found")
			}
			return nil, fmt.Errorf("chat: getting recipe from firestore: %w", err)
		}
		var recipe cookchatdb.Recipe
		if err := recipeDoc.DataTo(&recipe); err != nil {
			return nil, fmt.Errorf("chat: unmarshalling recipe: %w", err)
		}
		recipeContent := getVoiceContent(&recipe, language)
		recipeJSON, err := json.Marshal(recipeContent)
		if err != nil {
			return nil, fmt.Errorf("chat: marshalling recipe to JSON: %w", err)
		}
		prompt = llm.RecipeChatPrompt(ctx, string(recipeJSON))
		recipePrompt = "The recipe in structured JSON format is as follows:\n" + string(recipeJSON)
	} else if pid := req.GetPlanId(); pid != "" {
		col := h.store.Collection("users").Doc(userID).Collection("plans")
		doc, err := col.Doc(pid).Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("startchat: fetching plan: %w", err)
		}

		var plan cookchatdb.Plan
		if err := doc.DataTo(&plan); err != nil {
			return nil, fmt.Errorf("startchat: decoding plan: %w", err)
		}
		var steps []string
		for _, g := range plan.StepGroups {
			for _, s := range g.Steps {
				steps = append(steps, s.Description)
			}
		}
		stepsJSON, err := json.Marshal(steps)
		if err != nil {
			return nil, fmt.Errorf("startchat: marshalling plan: %w", err)
		}
		recipesCol := h.store.Collection("recipes")
		iter := recipesCol.Query.WhereEntity(firestore.PropertyFilter{
			Path:     "id",
			Operator: "in",
			Value:    plan.Recipes,
		}).Documents(ctx)
		defer iter.Stop()

		recipes := make([]cookchatdb.RecipeContent, 0, len(plan.Recipes))
		for {
			doc, err := iter.Next()
			if errors.Is(err, iterator.Done) {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("startchat: fetching recipe: %w", err)
			}
			var recipe cookchatdb.Recipe
			if err := doc.DataTo(&recipe); err != nil {
				return nil, fmt.Errorf("startchat: decoding recipe: %w", err)
			}
			recipeContent := getVoiceContent(&recipe, language)
			recipes = append(recipes, *recipeContent)
		}
		recipesJSON, err := json.Marshal(recipes)
		if err != nil {
			return nil, fmt.Errorf("startchat: marshalling recipes: %w", err)
		}

		prompt = llm.PlanChatPrompt(ctx, string(stepsJSON), string(recipesJSON))
		recipePrompt = fmt.Sprintf("The plan's step groups in structured JSON format are as follows:\n%s\n\nThe recipes in structured JSON format are as follows:\n%s", stepsJSON, recipesJSON)
	}

	if p := req.GetLlmPrompt(); p != "" && auth.IsCurioSwitchUser(ctx) {
		prompt = p + "\n\n" + recipePrompt
	}

	var res *frontendapi.StartChatResponse
	var err error
	switch req.GetModelProvider() {
	case frontendapi.StartChatRequest_MODEL_PROVIDER_UNSPECIFIED, frontendapi.StartChatRequest_MODEL_PROVIDER_GOOGLE_GENAI:
		res, err = h.startChatGemini(ctx, prompt)
	case frontendapi.StartChatRequest_MODEL_PROVIDER_OPENAI:
		res, err = h.startChatOpenAI(ctx, req, prompt)
	}

	if err != nil {
		return nil, err
	}

	switch language {
	case "en":
		res.StartMessage = "Hello!"
	default:
		res.StartMessage = "こんにちは！"
	}

	return res, nil
}

func (h *Handler) startChatOpenAI(ctx context.Context, req *frontendapi.StartChatRequest, prompt string) (*frontendapi.StartChatResponse, error) {
	// Existing clients persist "gpt-live-1" as the Live selection.
	if req.GetModel() == liveModel || req.GetModel() == "gpt-live-1" {
		return h.startChatLive(ctx, req, prompt)
	}
	model := "gpt-realtime-2.1-mini"
	if m := req.GetModel(); m != "" {
		model = m
	}
	res, err := h.openai.Realtime.ClientSecrets.New(ctx, realtime.ClientSecretNewParams{
		Session: realtime.ClientSecretNewParamsSessionUnion{
			OfRealtime: &realtime.RealtimeSessionCreateRequestParam{
				Model:        model,
				Instructions: openai.String(prompt),
				Audio: realtime.RealtimeAudioConfigParam{
					Output: realtime.RealtimeAudioConfigOutputParam{
						Voice: realtime.RealtimeAudioConfigOutputVoiceUnionParam{
							OfString: openai.String("marin"),
						},
					},
				},
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("startchat: creating OpenAI Realtime session: %w", err)
	}

	return &frontendapi.StartChatResponse{
		ChatApiKey:       res.Value,
		ChatModel:        model,
		ChatInstructions: prompt,
	}, nil
}

func getVoiceContent(recipe *cookchatdb.Recipe, language string) *cookchatdb.RecipeContent {
	if rlc := recipe.LocalizedContent[language+"-ai"]; rlc != nil {
		return rlc
	} else if rlc := recipe.LocalizedContent[language]; rlc != nil {
		return rlc
	}
	return &recipe.Content
}
