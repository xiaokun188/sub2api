package handler

import "testing"

func TestCanvasEmbedVideoModelAllowed(t *testing.T) {
	cases := []struct {
		name, authorization, model string
		want                       bool
	}{
		{"Wan 3", "Bearer s2ec1.grant", "wan3.0-video", true},
		{"Wan 3 Prime", "Bearer s2ec1.grant", "wan3.0-video-prime", true},
		{"other model", "Bearer s2ec1.grant", "seedance-2.0", false},
		{"older Wan", "Bearer s2ec1.grant", "wan2.7-i2v", false},
		{"regular API key remains unchanged", "Bearer sk-account", "seedance-2.0", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := canvasEmbedVideoModelAllowed(tc.authorization, tc.model); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
