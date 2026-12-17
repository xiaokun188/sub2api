package middleware

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMediaVideoTaskReadBillingExemptionIsScoped(t *testing.T) {
	for _, path := range []string{"/v1/videos/vid_sub2_123", "/videos/vid_sub2_123/content", "/v1/videos/generations/vid_sub2_123"} {
		require.True(t, isMediaVideoTaskRead(http.MethodGet, path), path)
		require.False(t, isMediaVideoTaskRead(http.MethodPost, path), path)
	}
	for _, path := range []string{"/v1/videos/other", "/v1/videos/vid_sub2_123/anything", "/v1/videos/vid_sub2_123/content/other"} {
		require.False(t, isMediaVideoTaskRead(http.MethodGet, path), path)
	}
}
