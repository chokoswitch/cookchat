// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package recipegen

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"google.golang.org/genai"

	commonconfig "github.com/curioswitch/cookchat/common/config"
	"github.com/curioswitch/cookchat/common/cookchatdb"
	"github.com/curioswitch/cookchat/common/gemini"
)

type imageTransport struct {
	started atomic.Int32
	resume  chan struct{}
}

func (tr *imageTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer func() { _ = req.Body.Close() }()
	var body struct {
		Model string `json:"model"`
	}
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("decoding image request: %w", err)
	}
	if body.Model == "gemini-nano-banana-3" {
		tr.started.Add(1)
		<-tr.resume
	}
	// Valid for translation and rewrite, but deliberately missing image data.
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":"{}"}]}]}`)),
	}, nil
}

func TestUnlimitedImageConcurrency(t *testing.T) {
	t.Parallel()

	if p := NewPostProcessor(nil, nil, nil); p.imageSlots != nil {
		t.Error("expected unlimited image concurrency by default")
	}
	if p := NewPostProcessor(nil, nil, nil, WithImageConcurrency(2), WithImageConcurrency(0)); p.imageSlots != nil {
		t.Error("expected a final zero limit to disable the concurrency limit")
	}
}

func TestImageConcurrencyAcrossRecipes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		tr := &imageTransport{resume: make(chan struct{})}
		client, err := genai.NewClient(t.Context(), &genai.ClientConfig{
			Backend:    genai.BackendGeminiAPI,
			APIKey:     "test",
			HTTPClient: &http.Client{Transport: tr},
		})
		if err != nil {
			t.Fatal(err)
		}
		p := NewPostProcessor(gemini.NewClient(client, commonconfig.Gemini{}), nil, nil, WithImageConcurrency(2))

		// Each recipe needs a main image and a step image.
		done := make(chan error, 2)
		for _, id := range []string{"a", "b"} {
			go func() {
				done <- p.PostProcessRecipe(t.Context(), &cookchatdb.Recipe{
					ID:      id,
					Content: cookchatdb.RecipeContent{Steps: make([]cookchatdb.RecipeStep, 1)},
				})
			}()
		}
		synctest.Wait()
		if got := tr.started.Load(); got != 2 {
			t.Errorf("started %d image requests while blocked, want 2", got)
		}

		ctx, cancel := context.WithCancel(t.Context())
		canceled := make(chan error, 1)
		go func() {
			_, err := p.generateImage(ctx, "c.jpg", "{}", "image")
			canceled <- err
		}()
		synctest.Wait()
		cancel()
		if err := <-canceled; !errors.Is(err, context.Canceled) {
			t.Errorf("waiting for a slot returned %v, want context.Canceled", err)
		}

		close(tr.resume)
		for range 2 {
			if err := <-done; err == nil || !strings.Contains(err.Error(), "no supported image data") {
				t.Errorf("PostProcessRecipe() error = %v, want missing image data", err)
			}
		}
		if got := tr.started.Load(); got != 4 {
			t.Errorf("started %d image requests after errors released slots, want 4", got)
		}
	})
}
