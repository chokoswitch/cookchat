// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package chatplan

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/cenkalti/backoff/v7"
	"google.golang.org/genai"
)

func TestStreamGenerationError(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name         string
		err          error
		receivedText bool
		permanent    bool
	}{
		{"invalid settings", genai.APIError{Code: http.StatusBadRequest}, false, true},
		{"wrapped invalid settings", fmt.Errorf("wrapped: %w", genai.APIError{Code: http.StatusBadRequest}), false, true},
		{"invalid credentials", genai.APIError{Code: http.StatusForbidden}, false, true},
		{"rate limit", genai.APIError{Code: http.StatusTooManyRequests}, false, false},
		{"request timeout", genai.APIError{Code: http.StatusRequestTimeout}, false, false},
		{"server unavailable", genai.APIError{Code: http.StatusServiceUnavailable}, false, false},
		{"transport error", errors.New("connection reset"), false, false},
		{"partial answer", genai.APIError{Code: http.StatusServiceUnavailable}, true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := fmt.Errorf("stream: %w", tt.err)
			got := streamGenerationError(err, tt.receivedText)
			if errors.Is(got, backoff.ErrPermanent) != tt.permanent {
				t.Fatalf("streamGenerationError() = %v, want permanent=%v", got, tt.permanent)
			}
			if !errors.Is(got, err) {
				t.Fatalf("streamGenerationError() did not preserve original error: %v", got)
			}
		})
	}
}

func TestVisibleStreamingContent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		text string
		want string
	}{
		{
			name: "shows a normal answer as it arrives",
			text: "2日分の献立ですね。",
			want: "2日分の献立ですね。",
		},
		{
			name: "waits while the control prefix is still ambiguous",
			text: "GENERATED MEAL",
			want: "",
		},
		{
			name: "never exposes generated plan JSON",
			text: "GENERATED MEAL PLAN\n[[{\"title\":\"カレー\"}]]",
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := visibleStreamingContent(tt.text); got != tt.want {
				t.Fatalf("visibleStreamingContent(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}
