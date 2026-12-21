// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package generateplan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	cloudtasks "cloud.google.com/go/cloudtasks/apiv2"
	taskspb "cloud.google.com/go/cloudtasks/apiv2/cloudtaskspb"
	discoveryengine "cloud.google.com/go/discoveryengine/apiv1"
	"cloud.google.com/go/firestore"
	"github.com/curioswitch/go-usegcp/middleware/firebaseauth"
	"google.golang.org/api/iterator"
	"google.golang.org/genai"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/curioswitch/cookchat/common/cookchatdb"
	frontendapi "github.com/curioswitch/cookchat/frontend/api/go"
	"github.com/curioswitch/cookchat/frontend/server/internal/config"
	"github.com/curioswitch/cookchat/frontend/server/internal/llm"
	tasksapi "github.com/curioswitch/cookchat/tasks/api/go"
)

func NewHandler(genAI *genai.Client, store *firestore.Client, search *discoveryengine.SearchClient, tasks *cloudtasks.Client, tasksConfig config.Tasks) *Handler {
	return &Handler{
		genAI:       genAI,
		store:       store,
		search:      search,
		tasks:       tasks,
		tasksConfig: tasksConfig,
	}
}

type Handler struct {
	genAI       *genai.Client
	store       *firestore.Client
	search      *discoveryengine.SearchClient
	tasks       *cloudtasks.Client
	tasksConfig config.Tasks
}

func (h *Handler) GeneratePlan(ctx context.Context, req *frontendapi.GeneratePlanRequest) (*frontendapi.GeneratePlanResponse, error) {
	recipeDocs := h.store.Collection("recipes").Query.Select("id", "title", "description", "ingredients", "additionalIngredients", "notes").
		WhereEntity(firestore.PropertyFilter{
			Path:     "source",
			Operator: "not-in",
			Value:    []string{string(cookchatdb.RecipeSourceAI), string(cookchatdb.RecipeSourceCookpad)},
		}).Documents(ctx)

	var content []*genai.Content

	reqJSONBytes, err := protojson.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("generateplan: marshalling user request to JSON: %w", err)
	}
	content = append(content, genai.NewContentFromText(string(reqJSONBytes), genai.RoleUser))

	for {
		doc, err := recipeDocs.Next()
		if errors.Is(err, iterator.Done) {
			break
		}

		recipeJSON, err := json.Marshal(doc.Data())
		if err != nil {
			return nil, fmt.Errorf("generateplan: marshalling recipe document to JSON: %w", err)
		}
		content = append(content, genai.NewContentFromText(string(recipeJSON), genai.RoleUser))
	}

	res, err := h.genAI.Models.GenerateContent(ctx, "gemini-4-hydrogen", content, &genai.GenerateContentConfig{
		SystemInstruction: genai.NewContentFromText(llm.GeneratePlanPrompt(), genai.RoleModel),
		ResponseMIMEType:  "application/json",
		ResponseSchema: &genai.Schema{
			Type:        "array",
			Description: "The days of the meal plan.",
			Items: &genai.Schema{
				Type:        "object",
				Description: "The recipes of a day in the meal plan.",
				Properties: map[string]*genai.Schema{
					"recipes": {
						Type:        "array",
						Description: "The recipe IDs for the day.",
						Items: &genai.Schema{
							Type: "string",
						},
					},
				},
				Required: []string{"recipes"},
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("generateplan: calling GenerateContent for plan: %w", err)
	}
	if len(res.Candidates) != 1 || len(res.Candidates[0].Content.Parts) != 1 || res.Candidates[0].Content.Parts[0].Text == "" {
		return nil, fmt.Errorf("generateplan: unexpected response from generate ai for plan: %v", res)
	}

	var plans []cookchatdb.Plan
	if err := json.Unmarshal([]byte(res.Candidates[0].Content.Parts[0].Text), &plans); err != nil {
		return nil, fmt.Errorf("generateplan: failed to unmarshal received plan: %w", err)
	}
	if len(plans) != int(req.GetNumDays()) {
		return nil, fmt.Errorf("generateplan: unexpected number of days in plan: got %d, want %d", len(plans), req.GetNumDays())
	}

	userID := firebaseauth.TokenFromContext(ctx).UID

	if err := h.store.RunTransaction(ctx, func(_ context.Context, t *firestore.Transaction) error {
		plansCol := h.store.Collection("users").Doc(userID).Collection("plans")
		now := time.Now()
		for i, plan := range plans {
			planDoc := plansCol.NewDoc()
			plan.ID = planDoc.ID
			plan.Status = cookchatdb.PlanStatusProcessing
			if len(plan.Recipes) > 3 {
				plan.Recipes = plan.Recipes[:3]
			}
			plan.ScheduledAt = now.Add(time.Duration(i) * 24 * time.Hour)
			plan.CreatedAt = now
			if err := t.Set(planDoc, plan); err != nil {
				return fmt.Errorf("generateplan: failed to set plan document: %w", err)
			}

			fillPlanReq, err := proto.Marshal(&tasksapi.FillPlanRequest{
				PlanId: plan.ID,
			})
			if err != nil {
				return fmt.Errorf("generateplan: marshaling fill plan request: %w", err)
			}

			fbTok := firebaseauth.RawTokenFromContext(ctx)

			task := &taskspb.CreateTaskRequest{
				Parent: h.tasksConfig.Queue,
				Task: &taskspb.Task{
					MessageType: &taskspb.Task_HttpRequest{
						HttpRequest: &taskspb.HttpRequest{
							HttpMethod: taskspb.HttpMethod_POST,
							Url:        h.tasksConfig.URL + "/tasksapi.TasksService/FillPlan",
							Headers: map[string]string{
								"Content-Type":             "application/proto",
								"Content-Length":           strconv.Itoa(len(fillPlanReq)),
								"X-Original-Authorization": "Bearer " + fbTok,
							},
							Body: fillPlanReq,
							AuthorizationHeader: &taskspb.HttpRequest_OidcToken{
								OidcToken: &taskspb.OidcToken{
									ServiceAccountEmail: h.tasksConfig.Invoker,
								},
							},
						},
					},
				},
			}
			if _, err := h.tasks.CreateTask(ctx, task); err != nil {
				return fmt.Errorf("generateplan: creating task: %w", err)
			}
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("generateplan: save plans: %w", err)
	}

	return &frontendapi.GeneratePlanResponse{}, nil
}
