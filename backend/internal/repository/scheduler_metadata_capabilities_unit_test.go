//go:build unit

package repository

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// buildSchedulerMetadataAccount 是调度候选的唯一投影出口，openAIAccountSkipReason
// 按 SupportsOpenAIEndpointCapability 判 capability_mismatch。Seedance 分支直接读
// credentials.openai_capabilities 且不走「未配置即放行」，所以该键一旦被裁掉，
// Seedance 账号在选号阶段必然被剔除，而 /v1/models 走 DB 全量仍会列出模型。
func TestSchedulerMetadataKeepsOpenAICapabilities(t *testing.T) {
	account := service.Account{
		ID:       1,
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":             "sk-test",
			"base_url":            "https://relay.example.com/api/v3",
			"openai_capabilities": []string{"seedance"},
		},
	}

	projected := buildSchedulerMetadataAccount(account)

	require.Equal(t, []string{"seedance"}, projected.Credentials["openai_capabilities"])
	require.Equal(t, "https://relay.example.com/api/v3", projected.Credentials["base_url"])
	require.True(t, projected.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilitySeedance))
}

func TestSchedulerMetadataDropsUnlistedCredentials(t *testing.T) {
	account := service.Account{
		ID:       2,
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":             "sk-test",
			"base_url":            "https://relay.example.com/api/v3",
			"openai_capabilities": []string{"seedance"},
			"model_mapping":       map[string]string{"seedance-2-5": "doubao-seedance-2-5-260628"},
			"unlisted_secret":     "drop-me",
		},
	}

	projected := buildSchedulerMetadataAccount(account)

	require.Equal(t, map[string]string{"seedance-2-5": "doubao-seedance-2-5-260628"}, projected.Credentials["model_mapping"])
	require.NotContains(t, projected.Credentials, "unlisted_secret")
}

func TestSchedulerMetadataKeepsVideoProtocols(t *testing.T) {
	for _, tc := range []struct {
		name     string
		protocol string
		want     bool
	}{
		{name: "dashscope", protocol: "dashscope_video", want: true},
		{name: "openai", protocol: "openai_videos", want: true},
		{name: "seedance", protocol: "seedance", want: true},
		{name: "image only", protocol: "dashscope_image", want: false},
		{name: "missing", protocol: "", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			credentials := map[string]any{"unlisted_secret": "drop-me"}
			if tc.protocol != "" {
				credentials["media_protocols"] = map[string]any{"wan3.0-video": tc.protocol}
			}
			account := service.Account{
				ID: 8, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
				Credentials: credentials,
			}
			projected := buildSchedulerMetadataAccount(account)
			payload, err := json.Marshal(projected)
			require.NoError(t, err)
			var cached service.Account
			require.NoError(t, json.Unmarshal(payload, &cached))
			require.Equal(t, tc.want, cached.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityMediaVideo))
			require.NotContains(t, cached.Credentials, "unlisted_secret")
			if tc.protocol != "" {
				require.Equal(t, tc.protocol, cached.MediaProtocol("wan3.0-video"))
			}
		})
	}
}
