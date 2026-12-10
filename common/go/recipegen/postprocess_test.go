// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package recipegen

import (
	"testing"

	"google.golang.org/genai"
)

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
