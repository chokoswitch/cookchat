// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package recipe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"cloud.google.com/go/firestore"
	"cloud.google.com/go/storage"
	"github.com/gocolly/colly/v2"
	"golang.org/x/sync/errgroup"
	"google.golang.org/genai"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/curioswitch/cookchat/common/cookchatdb"
	"github.com/curioswitch/cookchat/common/file"
	"github.com/curioswitch/cookchat/common/gemini"
	"github.com/curioswitch/cookchat/common/image"
	"github.com/curioswitch/cookchat/common/protoschema"
	crawlerapi "github.com/curioswitch/cookchat/crawler/api/go"
	"github.com/curioswitch/cookchat/crawler/server/internal/recipeai"
)

var errMalformedID = errors.New("cookpad:recipe: malformed ID in existing recipe")

type howToStep struct {
	Text string `json:"text"`
}

type recipeSchema struct {
	Type               string      `json:"@type"`
	Description        string      `json:"description"`
	Name               string      `json:"name"`
	RecipeIngredient   []string    `json:"recipeIngredient"`
	RecipeInstructions []howToStep `json:"recipeInstructions"`
	RecipeYield        string      `json:"recipeYield"`
}

type orangepadSchema struct {
	Graph []recipeSchema `json:"@graph"`
}

func NewHandler(baseCollector *colly.Collector, store *firestore.Client, storage *storage.Client, genAI *genai.Client, publicBucket string) *Handler {
	return &Handler{
		baseCollector: baseCollector,
		store:         store,
		images:        image.NewWriter(file.NewIO(storage, publicBucket)),
		genAI:         genAI,
	}
}

type Handler struct {
	baseCollector *colly.Collector
	store         *firestore.Client
	images        *image.Writer
	genAI         *genai.Client
}

func (h *Handler) CrawlRecipe(ctx context.Context, req *crawlerapi.CrawlRecipeRequest) (*crawlerapi.CrawlRecipeResponse, error) {
	// Avoid clone since we don't want to share storage.
	c := colly.NewCollector(
		colly.UserAgent(h.baseCollector.UserAgent),
		colly.StdlibContext(ctx),
	)

	var recipe *cookchatdb.Recipe

	var sourceID string
	var source cookchatdb.RecipeSource
	switch {
	case strings.HasPrefix(req.GetUrl(), "https://www.orangepage.net/recipes/"):
		sourceID = req.GetUrl()[len("https://www.orangepage.net/recipes/"):]
		source = cookchatdb.RecipeSourceOrangePage
	case strings.HasPrefix(req.GetUrl(), "https://delishkitchen.tv/recipes/"):
		sourceID = req.GetUrl()[len("https://delishkitchen.tv/recipes/"):]
		source = cookchatdb.RecipeSourceDelishKitchen
	default:
		return nil, fmt.Errorf("recipe: unsupported recipe URL: %s", req.GetUrl())
	}

	recipes := h.store.Collection("recipes")
	doc := recipes.Doc(fmt.Sprintf("%s-%s", source, sourceID))
	existing, err := doc.Get(ctx)
	if err != nil && status.Code(err) != codes.NotFound {
		return nil, fmt.Errorf("recipe: failed to get existing recipe: %w", err)
	}
	if existing.Exists() {
		var recipe *cookchatdb.Recipe
		if err := existing.DataTo(&recipe); err != nil {
			return nil, fmt.Errorf("recipe: failed to unmarshal existing recipe: %w", err)
		}
		if err := h.postProcessRecipe(ctx, recipe); err != nil {
			return nil, err
		}
		if _, err := doc.Set(ctx, recipe); err != nil {
			return nil, fmt.Errorf("recipe: failed to update existing recipe: %w", err)
		}
		return &crawlerapi.CrawlRecipeResponse{}, nil
	}

	// Follow firestore conventions for IDs, though we don't use it in the actual document ID.
	recipeID := recipes.NewDoc().ID

	c.OnHTML(`script[type="application/ld+json"]`, func(e *colly.HTMLElement) {
		if recipe != nil {
			return
		}

		var recipeJSON recipeSchema

		switch source { //nolint:exhaustive
		case cookchatdb.RecipeSourceOrangePage:
			var schema orangepadSchema
			if err := json.Unmarshal([]byte(e.Text), &schema); err != nil {
				// TODO: Log errors
				return
			}
			if len(schema.Graph) < 3 {
				// TODO: Log errors
				return
			}
			recipeJSON = schema.Graph[2]
		case cookchatdb.RecipeSourceDelishKitchen:
			if err := json.Unmarshal([]byte(e.Text), &recipeJSON); err != nil {
				// TODO: Log errors
				return
			}
			if recipeJSON.Type != "Recipe" {
				return
			}
		default:
			// Should not happen.
			return
		}

		description := recipeJSON.Description
		servingSize := recipeJSON.RecipeYield

		ingredients := make([]cookchatdb.RecipeIngredient, len(recipeJSON.RecipeIngredient))
		for i, ingredientText := range recipeJSON.RecipeIngredient {
			name, quantity, _ := strings.Cut(ingredientText, " ")
			ingredients[i] = cookchatdb.RecipeIngredient{
				Name:     name,
				Quantity: quantity,
			}
		}

		steps := make([]cookchatdb.RecipeStep, len(recipeJSON.RecipeInstructions))
		for i, stepJSON := range recipeJSON.RecipeInstructions {
			steps[i] = cookchatdb.RecipeStep{
				Description: stepJSON.Text,
			}
		}

		recipe = &cookchatdb.Recipe{
			ID:       recipeID,
			Source:   source,
			SourceID: sourceID,
			Content: cookchatdb.RecipeContent{
				Title:       recipeJSON.Name,
				Description: description,
				Ingredients: ingredients,
				Steps:       steps,
				ServingSize: servingSize,
			},
			LanguageCode: "ja",
		}
	})

	if err := c.Visit(req.GetUrl()); err != nil {
		return nil, fmt.Errorf("recipe: failed to scrape page: %w", err)
	}

	if err := h.postProcessRecipe(ctx, recipe); err != nil {
		return nil, err
	}

	if _, err := doc.Create(ctx, recipe); err != nil {
		if status.Code(err) != codes.AlreadyExists {
			return nil, fmt.Errorf("recipe: failed to create recipe: %w", err)
		}
		existing, err := doc.Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("recipe: failed to get existing recipe: %w", err)
		}
		// TODO: We can save an RPC by using a merge instead of fetching, but it's tedious since
		// it doesn't support structs.
		id, ok := existing.Data()["id"].(string)
		if !ok {
			return nil, errMalformedID
		}
		recipe.ID = id
		if _, err := doc.Set(ctx, recipe); err != nil {
			return nil, fmt.Errorf("recipe: failed to update recipe: %w", err)
		}
	}

	return &crawlerapi.CrawlRecipeResponse{}, nil
}

func (h *Handler) postProcessRecipe(ctx context.Context, recipe *cookchatdb.Recipe) error {
	if recipe == nil {
		return errors.New("recipe: no recipe found")
	}
	sourceJSON, err := json.Marshal(recipe.Content)
	if err != nil {
		return fmt.Errorf("recipe: failed to marshal recipe content: %w", err)
	}

	rewritten, err := gemini.GenerateJSON[cookchatdb.RecipeContent](ctx, h.genAI,
		"Read the provided recipe and return the same recipe, with title, recipe description, and step description updated to be told by you, in Japanese. Do not copy-paste the input as-is, but update these by retelling them. Keep the same recipe and preserve the number and order of steps. Return all other fields as-is from the input.", protoschema.RecipeContent, string(sourceJSON))
	if err != nil {
		return fmt.Errorf("recipe: recreate recipe: %w", err)
	}
	// Keep each rewritten description paired with its original image.
	if len(rewritten.Steps) != len(recipe.Content.Steps) {
		return fmt.Errorf("recipe: rewrite changed step count from %d to %d", len(recipe.Content.Steps), len(rewritten.Steps))
	}
	recipe.Content.Title = rewritten.Title
	recipe.Content.Description = rewritten.Description
	for i, step := range rewritten.Steps {
		recipe.Content.Steps[i].Description = step.Description
	}

	hasImage := recipe.ImageURL != "" || slices.ContainsFunc(recipe.StepImageURLs, func(url string) bool { return url != "" })

	if len(recipe.StepImageURLs) == 0 {
		recipe.StepImageURLs = make([]string, len(recipe.Content.Steps))
		for i, step := range recipe.Content.Steps {
			recipe.StepImageURLs[i] = step.ImageURL
			if step.ImageURL != "" {
				hasImage = true
			}
		}
	}

	if !hasImage {
		sourceJSON, err := json.Marshal(recipe.Content)
		if err != nil {
			return fmt.Errorf("recipe: encoding rewritten recipe: %w", err)
		}
		prompts := []string{
			"Generate a photo for the provided recipe. This usually represents the final product. If you cannot generate a photo with confidence it represents the recipe, do not return an image.",
		}
		for range recipe.Content.Steps {
			prompts = append(prompts, "Generate a photo for the provided recipe step. This usually represents the ingredients used in the step and possibly action described in the step. If you cannot generate a photo with confidence it represents the step, do not return an image.")
		}

		var grp errgroup.Group
		imageURLs := make([]string, len(prompts))
		for i, prompt := range prompts {
			grp.Go(func() error {
				var content string
				if i == 0 {
					content = string(sourceJSON)
				} else {
					content = recipe.Content.Steps[i-1].Description
				}

				blob, err := gemini.GenerateImage(ctx, h.genAI, prompt, content)
				if errors.Is(err, gemini.ErrNoImage) {
					return nil
				}
				if err != nil {
					return fmt.Errorf("recipe: generating image: %w", err)
				}
				filename := "main-image.jpg"
				if i > 0 {
					filename = fmt.Sprintf("step-%03d.jpg", i-1)
				}
				path := fmt.Sprintf("recipes/%s/%s", recipe.ID, filename)
				url, err := h.images.WriteGenAIImage(ctx, path, blob)
				if err != nil {
					return fmt.Errorf("recipe: saving image to storage: %w", err)
				}
				imageURLs[i] = url
				return nil
			})
		}
		if err := grp.Wait(); err != nil {
			return err
		}
		recipe.ImageURL = imageURLs[0]
		recipe.StepImageURLs = imageURLs[1:]
		for i := 1; i < len(imageURLs); i++ {
			recipe.Content.Steps[i-1].ImageURL = imageURLs[i]
		}
	}

	if err := recipeai.TranslateAndClassify(ctx, h.genAI, recipe); err != nil {
		return fmt.Errorf("recipe: processing %s: %w", recipe.ID, err)
	}
	return nil
}
