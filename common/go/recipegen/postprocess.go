// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package recipegen

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"cloud.google.com/go/firestore"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"
	"google.golang.org/genai"

	"github.com/curioswitch/cookchat/common/cookchatdb"
	"github.com/curioswitch/cookchat/common/image"
	"github.com/curioswitch/cookchat/common/prompts"
	"github.com/curioswitch/cookchat/common/protoschema"
)

type PostProcessor struct {
	genAI      *genai.Client
	store      *firestore.Client
	images     *image.Writer
	imageSlots *semaphore.Weighted
}

type config struct {
	imageConcurrency int64
}

// Option configures a PostProcessor.
type Option func(*config)

// WithImageConcurrency limits concurrent image generation and uploads across
// all recipes sharing the processor. The default of zero leaves them unlimited.
func WithImageConcurrency(limit int64) Option {
	return func(cfg *config) {
		cfg.imageConcurrency = limit
	}
}

func NewPostProcessor(genAI *genai.Client, store *firestore.Client, images *image.Writer, opts ...Option) *PostProcessor {
	var cfg config
	for _, opt := range opts {
		opt(&cfg)
	}

	p := &PostProcessor{
		genAI:  genAI,
		store:  store,
		images: images,
	}
	if cfg.imageConcurrency != 0 {
		p.imageSlots = semaphore.NewWeighted(cfg.imageConcurrency)
	}
	return p
}

func (p *PostProcessor) PostProcessRecipe(ctx context.Context, recipe *cookchatdb.Recipe) error {
	if recipe.LanguageCode == "" {
		recipe.LanguageCode = string(cookchatdb.LanguageCodeJa)
	}
	var targetLanguages []cookchatdb.LanguageCode
	for _, code := range cookchatdb.AllLanguageCodes {
		if recipe.LanguageCode != string(code) {
			targetLanguages = append(targetLanguages, code)
		}
	}

	contentJSONBytes, err := json.Marshal(recipe.Content)
	if err != nil {
		return fmt.Errorf("recipegen: marshalling recipe content for postprocessing: %w", err)
	}
	contentJSON := string(contentJSONBytes)
	if recipe.LocalizedContent == nil {
		recipe.LocalizedContent = map[string]*cookchatdb.RecipeContent{}
	}
	var localizedContentMu sync.Mutex

	var translations errgroup.Group
	for _, lang := range targetLanguages {
		translations.Go(func() error {
			cnt, err := p.translateRecipe(ctx, recipe.ID, contentJSON, cookchatdb.LanguageCode(recipe.LanguageCode), lang)
			if err != nil {
				return err
			}
			localizedContentMu.Lock()
			recipe.LocalizedContent[string(lang)] = cnt
			localizedContentMu.Unlock()
			return nil
		})
	}
	if err := translations.Wait(); err != nil {
		return err
	}

	var grp errgroup.Group
	for _, lang := range cookchatdb.AllLanguageCodes {
		langAI := string(lang) + "-ai"
		localizedContentMu.Lock()
		existingRewrite := recipe.LocalizedContent[langAI]
		langContent := recipe.LocalizedContent[string(lang)]
		localizedContentMu.Unlock()
		if existingRewrite != nil && existingRewrite.Version == prompts.VerRewriteRecipe {
			continue
		}
		var langContentJSON string
		if langContent != nil {
			cj, err := json.Marshal(langContent)
			if err != nil {
				return fmt.Errorf("recipegen: marshalling recipe content for rewrite: %w", err)
			}
			langContentJSON = string(cj)
		} else {
			langContentJSON = contentJSON
		}
		grp.Go(func() error {
			cnt, err := p.rewriteRecipe(ctx, recipe.ID, langContentJSON)
			if err != nil {
				return err
			}
			localizedContentMu.Lock()
			recipe.LocalizedContent[langAI] = cnt
			localizedContentMu.Unlock()
			return nil
		})
	}
	if recipe.ImageURL == "" {
		grp.Go(func() error {
			path := fmt.Sprintf("recipes/%s/main-image.jpg", recipe.ID)
			url, err := p.generateImage(ctx, path, contentJSON, prompts.RecipeImage())
			if err != nil {
				return err
			}
			recipe.ImageURL = url
			return nil
		})
	}

	if len(recipe.StepImageURLs) == 0 {
		recipe.StepImageURLs = make([]string, len(recipe.Content.Steps))
		for i := range recipe.Content.Steps {
			grp.Go(func() error {
				path := fmt.Sprintf("recipes/%s/step-%02d.jpg", recipe.ID, i)
				url, err := p.generateImage(ctx, path, contentJSON, prompts.RecipeStepImages(i))
				if err != nil {
					return err
				}
				recipe.StepImageURLs[i] = url
				return nil
			})
		}
	}

	if err := grp.Wait(); err != nil {
		return err
	}

	return nil
}

func (p *PostProcessor) translateRecipe(ctx context.Context, rID string, contentJSON string, from cookchatdb.LanguageCode, to cookchatdb.LanguageCode) (*cookchatdb.RecipeContent, error) {
<<<<<<< Updated upstream
	res, err := p.genAI.Models.GenerateContent(ctx, "gemini-4-hydrogen", []*genai.Content{
		genai.NewContentFromText(contentJSON, genai.RoleUser),
	}, &genai.GenerateContentConfig{
		SystemInstruction: genai.NewContentFromText(prompts.TranslateRecipe(from, to), genai.RoleModel),
		ResponseMIMEType:  "application/json",
		ResponseSchema:    cookchatdb.RecipeContentSchema,
	})
=======
	content, err := gemini.GenerateJSON[cookchatdb.RecipeContent](ctx, p.genAI, prompts.TranslateRecipe(from, to), protoschema.RecipeContent, contentJSON)
>>>>>>> Stashed changes
	if err != nil {
		return nil, fmt.Errorf("recipegen: translating recipe %s from %s to %s: %w", rID, from, to, err)
	}
	text := res.Text()
	if text == "" {
		return nil, fmt.Errorf("recipegen: unexpected response from genai for translation request: %v", res)
	}

	var content cookchatdb.RecipeContent
	if err := json.Unmarshal([]byte(text), &content); err != nil {
		return nil, fmt.Errorf("recipegen: unmarshalling translated recipe %s from %s to %s: %w", rID, from, to, err)
	}
	content.Version = prompts.VerTranslateRecipe
	return &content, nil
}

func (p *PostProcessor) rewriteRecipe(ctx context.Context, rID string, contentJSON string) (*cookchatdb.RecipeContent, error) {
<<<<<<< Updated upstream
	res, err := p.genAI.Models.GenerateContent(ctx, "gemini-4-hydrogen", []*genai.Content{
		genai.NewContentFromText(contentJSON, genai.RoleUser),
	}, &genai.GenerateContentConfig{
		SystemInstruction: genai.NewContentFromText(prompts.RewriteRecipe(), genai.RoleModel),
		ResponseMIMEType:  "application/json",
		ResponseSchema:    cookchatdb.RecipeContentSchema,
	})
=======
	content, err := gemini.GenerateJSON[cookchatdb.RecipeContent](ctx, p.genAI, prompts.RewriteRecipe(), protoschema.RecipeContent, contentJSON)
>>>>>>> Stashed changes
	if err != nil {
		return nil, fmt.Errorf("recipegen: rewriting recipe %s: %w", rID, err)
	}
	text := res.Text()
	if text == "" {
		return nil, fmt.Errorf("recipegen: unexpected response from genai for rewrite request: %v", res)
	}

	var content cookchatdb.RecipeContent
	if err := json.Unmarshal([]byte(text), &content); err != nil {
		return nil, fmt.Errorf("recipegen: unmarshalling rewritten recipe %s: %w", rID, err)
	}
	content.Version = prompts.VerRewriteRecipe
	return &content, nil
}

func (p *PostProcessor) generateImage(ctx context.Context, path, contentJSON, prompt string) (string, error) {
	// Acquire before Gemini returns any image bytes and hold through conversion and upload.
	if p.imageSlots != nil {
		if err := p.imageSlots.Acquire(ctx, 1); err != nil {
			return "", fmt.Errorf("recipegen: waiting to generate %s: %w", path, err)
		}
		defer p.imageSlots.Release(1)
	}

	res, err := p.genAI.Models.GenerateContent(ctx, "gemini-nano-banana-3", genai.Text(contentJSON), &genai.GenerateContentConfig{
		ResponseModalities: []string{"IMAGE"},
		ThinkingConfig:     &genai.ThinkingConfig{ThinkingLevel: genai.ThinkingLevelMinimal},
		SystemInstruction:  genai.NewContentFromText(prompt, genai.RoleModel),
	})
	if err != nil {
		return "", fmt.Errorf("recipegen: generating %s: %w", path, err)
	}
	blob, err := generatedImage(res)
	if err != nil {
		return "", fmt.Errorf("recipegen: generating %s: %w", path, err)
	}

	url, err := p.images.WriteGenAIImage(ctx, path, blob)
	if err != nil {
		return "", fmt.Errorf("recipegen: writing %s: %w", path, err)
	}
	return url, nil
}

func generatedImage(res *genai.GenerateContentResponse) (*genai.Blob, error) {
	if res == nil || len(res.Candidates) != 1 || res.Candidates[0] == nil || res.Candidates[0].Content == nil {
		return nil, errors.New("expected one image generation candidate with content")
	}
	candidate := res.Candidates[0]
	for _, part := range candidate.Content.Parts {
		if part == nil || part.InlineData == nil || part.Thought {
			continue
		}
		blob := part.InlineData
		if (blob.MIMEType == "image/jpeg" || blob.MIMEType == "image/png") && len(blob.Data) > 0 {
			return blob, nil
		}
	}
	return nil, fmt.Errorf("image generation returned no supported image data (finish reason: %s)", candidate.FinishReason)
}
