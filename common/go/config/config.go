// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

// Package config defines configuration shared by CookChat servers.
package config

// CookChat is embedded alongside CurioStack's common server configuration.
type CookChat struct {
	Gemini Gemini `koanf:"gemini"`
}

// Gemini configures CookChat's Gemini interactions.
type Gemini struct {
	// CaptureContent includes prompts, responses, and tool arguments in inference logs.
	CaptureContent bool `koanf:"captureContent"`
}
