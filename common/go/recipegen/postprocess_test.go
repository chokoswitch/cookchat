// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package recipegen

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"google.golang.org/genai"

	"github.com/curioswitch/cookchat/common/cookchatdb"
)

type imageTransport struct {
	started atomic.Int32
	resume  chan struct{}
}

func (tr *imageTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if strings.Contains(req.URL.Path, "nano-banana") {
		tr.started.Add(1)
		<-tr.resume
	}
	// Valid for translation and rewrite, but deliberately missing image data.
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"candidates":[{"content":{"parts":[{"text":"{}"}]}}]}`)),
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
		p := NewPostProcessor(client, nil, nil, WithImageConcurrency(2))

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

func TestGeneratedImage(t *testing.T) {
	t.Parallel()

	jpeg := &genai.Blob{MIMEType: "image/jpeg", Data: []byte("jpeg")}
	png := &genai.Blob{MIMEType: "image/png", Data: []byte("png")}
	response := func(parts ...*genai.Part) *genai.GenerateContentResponse {
		return &genai.GenerateContentResponse{Candidates: []*genai.Candidate{{
			Content: &genai.Content{Parts: parts},
		}}}
	}
	tests := []struct {
		name string
		res  *genai.GenerateContentResponse
		want *genai.Blob
	}{
		{name: "text before image", res: response(&genai.Part{Text: "Here is the image"}, &genai.Part{InlineData: jpeg}), want: jpeg},
		{name: "png image", res: response(&genai.Part{InlineData: png}), want: png},
		{name: "nil part before image", res: response(nil, &genai.Part{InlineData: jpeg}), want: jpeg},
		{name: "skip thought image", res: response(&genai.Part{Thought: true, InlineData: jpeg}, &genai.Part{InlineData: png}), want: png},
		{name: "nil response"},
		{name: "no candidates", res: &genai.GenerateContentResponse{}},
		{name: "nil candidate", res: &genai.GenerateContentResponse{Candidates: []*genai.Candidate{nil}}},
		{name: "no content", res: &genai.GenerateContentResponse{Candidates: []*genai.Candidate{{}}}},
		{name: "multiple candidates", res: &genai.GenerateContentResponse{Candidates: []*genai.Candidate{{}, {}}}},
		{name: "no parts", res: response()},
		{name: "text only", res: response(&genai.Part{Text: "Unable to generate image"})},
		{name: "unsupported image", res: response(&genai.Part{InlineData: &genai.Blob{MIMEType: "image/webp", Data: []byte("webp")}})},
		{name: "empty image", res: response(&genai.Part{InlineData: &genai.Blob{MIMEType: "image/png"}})},
		{name: "thought image only", res: response(&genai.Part{Thought: true, InlineData: jpeg})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := generatedImage(tt.res)
			if tt.want == nil {
				if err == nil {
					t.Fatal("generatedImage() returned no error for a response without a supported image")
				}
				return
			}
			if err != nil {
				t.Fatalf("generatedImage() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("generatedImage() = %v, want %v", got, tt.want)
			}
		})
	}
}
