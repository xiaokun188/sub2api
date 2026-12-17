package service

import "strings"

// Media protocols are configured per public or mapped model on an API-key
// account. An explicit protocol avoids guessing from a relay's hostname.
const (
	MediaProtocolOpenAIImages                                   = "openai_images"
	MediaProtocolOpenAIVideos                                   = "openai_videos"
	MediaProtocolDashScopeImage                                 = "dashscope_image"
	MediaProtocolDashScopeVideo                                 = "dashscope_video"
	MediaProtocolSeedance                                       = "seedance"
	OpenAIEndpointCapabilityMediaVideo OpenAIEndpointCapability = "media_video"
)

func (a *Account) HasMediaVideoProtocol() bool {
	if a == nil || a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey {
		return false
	}
	switch values := a.Credentials["media_protocols"].(type) {
	case map[string]any:
		for _, raw := range values {
			if value, ok := raw.(string); ok && isMediaVideoProtocol(value) {
				return true
			}
		}
	case map[string]string:
		for _, value := range values {
			if isMediaVideoProtocol(value) {
				return true
			}
		}
	}
	return false
}

func isMediaVideoProtocol(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case MediaProtocolOpenAIVideos, MediaProtocolDashScopeVideo, MediaProtocolSeedance:
		return true
	}
	return false
}

func (a *Account) MediaProtocol(model string) string {
	if a == nil || a.Credentials == nil {
		return ""
	}
	raw, ok := a.Credentials["media_protocols"]
	if !ok {
		return ""
	}
	model = strings.TrimSpace(model)
	lookup := func(key string) string {
		switch values := raw.(type) {
		case map[string]any:
			if value, ok := values[key].(string); ok {
				return strings.ToLower(strings.TrimSpace(value))
			}
		case map[string]string:
			return strings.ToLower(strings.TrimSpace(values[key]))
		}
		return ""
	}
	if protocol := lookup(model); protocol != "" {
		return protocol
	}
	return lookup("*")
}

func isWanCompatibleImageModel(model string) bool {
	model = strings.ToLower(strings.TrimSpace(model))
	return strings.HasPrefix(model, "wan-") || strings.HasPrefix(model, "wanx") || strings.HasPrefix(model, "wan2.") || strings.HasPrefix(model, "wan2-")
}
