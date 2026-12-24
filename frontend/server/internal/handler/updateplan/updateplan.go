// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package updateplan

import (
	"context"
	"fmt"

	"cloud.google.com/go/firestore"
	"github.com/curioswitch/go-usegcp/middleware/firebaseauth"

	"github.com/curioswitch/cookchat/common/cookchatdb"
	"github.com/curioswitch/cookchat/common/gemini"
	"github.com/curioswitch/cookchat/common/planexec"
	frontendapi "github.com/curioswitch/cookchat/frontend/api/go"
)

func NewHandler(genAI *gemini.Client, store *firestore.Client) *Handler {
	return &Handler{
		genAI: genAI,
		store: store,
	}
}

type Handler struct {
	genAI *gemini.Client
	store *firestore.Client
}

func (h *Handler) UpdatePlan(ctx context.Context, req *frontendapi.UpdatePlanRequest) (*frontendapi.UpdatePlanResponse, error) {
	rDocs, err := h.store.Collection("recipes").Query.WhereEntity(firestore.PropertyFilter{
		Path: "id", Operator: "in", Value: req.GetRecipeIds(),
	}).Documents(ctx).GetAll()
	if err != nil {
		return nil, fmt.Errorf("updateplan: fetching recipes for plan: %w", err)
	}
	recipes := make([]cookchatdb.Recipe, len(rDocs))
	for i, doc := range rDocs {
		if err := doc.DataTo(&recipes[i]); err != nil {
			return nil, fmt.Errorf("updateplan: failed to unmarshal recipe document: %w", err)
		}
	}

	plan := cookchatdb.Plan{
		ID:      req.GetPlanId(),
		Recipes: req.GetRecipeIds(),
	}
	if err := planexec.Populate(ctx, h.genAI, recipes, &plan); err != nil {
		return nil, fmt.Errorf("updateplan: %w", err)
	}

	userID := firebaseauth.TokenFromContext(ctx).UID
	plansCol := h.store.Collection("users").Doc(userID).Collection("plans")
	planID := plan.ID
	planDoc := plansCol.Doc(planID)
	if _, err := planDoc.Set(ctx, plan); err != nil {
		return nil, fmt.Errorf("updateplan: failed to set plan document: %w", err)
	}

	return &frontendapi.UpdatePlanResponse{}, nil
}
