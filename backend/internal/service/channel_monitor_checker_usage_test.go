//go:build unit

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseMonitorUsage(t *testing.T) {
	tests := []struct {
		name     string
		provider string
		apiMode  string
		body     string
		want     MonitorUsageTokens
	}{
		{
			name:     "anthropic cache usage",
			provider: MonitorProviderAnthropic,
			body:     `{"usage":{"input_tokens":10,"output_tokens":4,"cache_creation_input_tokens":3,"cache_read_input_tokens":2}}`,
			want:     MonitorUsageTokens{InputTokens: 10, OutputTokens: 4, CacheCreationTokens: 3, CacheReadTokens: 2},
		},
		{
			name:     "openai chat cached input is separated",
			provider: MonitorProviderOpenAI,
			apiMode:  MonitorAPIModeChatCompletions,
			body:     `{"usage":{"prompt_tokens":15,"completion_tokens":4,"prompt_tokens_details":{"cached_tokens":3}}}`,
			want:     MonitorUsageTokens{InputTokens: 12, OutputTokens: 4, CacheReadTokens: 3},
		},
		{
			name:     "openai responses cached input is separated",
			provider: MonitorProviderOpenAI,
			apiMode:  MonitorAPIModeResponses,
			body:     `{"usage":{"input_tokens":15,"output_tokens":4,"input_tokens_details":{"cached_tokens":3}}}`,
			want:     MonitorUsageTokens{InputTokens: 12, OutputTokens: 4, CacheReadTokens: 3},
		},
		{
			name:     "gemini cached input is separated",
			provider: MonitorProviderGemini,
			body:     `{"usageMetadata":{"promptTokenCount":15,"candidatesTokenCount":4,"cachedContentTokenCount":3}}`,
			want:     MonitorUsageTokens{InputTokens: 12, OutputTokens: 4, CacheReadTokens: 3},
		},
		{
			name:     "missing usage",
			provider: MonitorProviderOpenAI,
			body:     `{"choices":[]}`,
			want:     MonitorUsageTokens{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, parseMonitorUsage(tt.provider, tt.apiMode, []byte(tt.body)))
		})
	}
}
