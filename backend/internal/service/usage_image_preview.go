package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/draw"
	"image/jpeg"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	usageImagePreviewTTL             = 24 * time.Hour
	usageImagePreviewEdge            = 768
	usageImagePreviewMaxSources      = 4
	usageImagePreviewMaxEncodedBytes = 24 << 20
)

// Bound the amount of image data retained by queued and active preview work.
var usageImagePreviewSlots = make(chan struct{}, 4)

type usageImagePreviewCache interface {
	SetUsageImagePreview(context.Context, *UsageLog, [][]byte, time.Duration) error
	GetUsageImagePreview(context.Context, *UsageLog) ([][]byte, error)
}

type usageImagePreviewSource struct{ encoded, url string }

// UsageImagePreview owns a slot until discarded or handed to a preview worker.
// Its contents never go into the usage log or billing fingerprint.
type UsageImagePreview struct {
	sources []usageImagePreviewSource
}

// CaptureUsageImagePreview returns a fixed diagnostic code when no preview was captured.
func (s *OpenAIGatewayService) CaptureUsageImagePreview(body []byte) (*UsageImagePreview, string) {
	if _, ok := s.cache.(usageImagePreviewCache); !ok {
		return nil, "cache_unavailable"
	}
	if len(body) > 32<<20 {
		return nil, "response_too_large"
	}
	select {
	case usageImagePreviewSlots <- struct{}{}:
	default:
		return nil, "capacity_exhausted"
	}
	preview := &UsageImagePreview{}
	remaining := usageImagePreviewMaxEncodedBytes
	items := gjson.GetBytes(body, "data")
	if !items.IsArray() || !gjson.ValidBytes(body) {
		<-usageImagePreviewSlots
		return nil, "invalid_image_response"
	}
	items.ForEach(func(_, item gjson.Result) bool {
		if !item.IsObject() {
			return true
		}
		encoded, url := item.Get("b64_json").String(), item.Get("url").String()
		if len(url) > 16<<10 && !strings.EqualFold(url[:5], "data:") {
			url = ""
		}
		if len(encoded) > remaining {
			encoded = ""
		}
		if len(url) > remaining-len(encoded) {
			url = ""
		}
		if encoded != "" || url != "" {
			preview.sources = append(preview.sources, usageImagePreviewSource{strings.Clone(encoded), strings.Clone(url)})
			remaining -= len(encoded) + len(url)
		}
		return len(preview.sources) < usageImagePreviewMaxSources
	})
	if len(preview.sources) == 0 {
		<-usageImagePreviewSlots
		return nil, "no_usable_image_source"
	}
	return preview, ""
}

func (p *UsageImagePreview) Discard() {
	if p != nil && p.sources != nil {
		p.sources = nil
		<-usageImagePreviewSlots
	}
}

func (s *OpenAIGatewayService) startUsageImagePreview(p *UsageImagePreview, record *UsageLog, account *Account) {
	cache, ok := s.cache.(usageImagePreviewCache)
	if p == nil || len(p.sources) == 0 || !ok || record.ID <= 0 {
		return
	}
	sources := p.sources
	p.sources = nil
	go func() {
		defer func() { <-usageImagePreviewSlots }()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		log := logger.L().With(zap.Int64("usage_id", record.ID))
		var previews [][]byte
		var failedReason string
		for _, source := range sources {
			if ctx.Err() != nil {
				failedReason = "worker_timeout"
				break
			}
			preview, reason := makeUsageImagePreview(source.encoded)
			if preview == nil && source.url != "" {
				fetchCtx, cancelFetch := context.WithTimeout(ctx, 3*time.Second)
				encoded, err := s.fetchOpenAIImageURLBase64(fetchCtx, account, source.url)
				timedOut := fetchCtx.Err() == context.DeadlineExceeded
				cancelFetch()
				if err == nil {
					preview, reason = makeUsageImagePreview(encoded)
				} else if timedOut {
					reason = "download_timeout"
				} else {
					reason = "download_failed"
				}
			}
			if preview != nil {
				previews = append(previews, preview)
			} else {
				failedReason = reason
			}
		}
		if len(previews) < len(sources) {
			// Raw errors may contain signed URLs or other upstream secrets.
			log.Warn("openai.images.preview_processing_failed", zap.String("reason", failedReason), zap.Int("processed_count", len(previews)))
		}
		if len(previews) > 0 {
			cacheCtx, cancelCache := context.WithTimeout(context.Background(), time.Second)
			defer cancelCache()
			if err := cache.SetUsageImagePreview(cacheCtx, record, previews, usageImagePreviewTTL); err != nil {
				log.Warn("openai.images.preview_cache_write_failed")
			} else {
				log.Debug("openai.images.preview_cached", zap.Int("count", len(previews)))
			}
		}
	}()
}

func makeUsageImagePreview(encoded string) ([]byte, string) {
	if len(encoded) == 0 || len(encoded) > usageImagePreviewMaxEncodedBytes {
		return nil, "image_payload_size"
	}
	data, err := base64.StdEncoding.DecodeString(normalizeOpenAIImageBase64(encoded))
	if err != nil || len(data) > openAIImageMaxDownloadBytes || !isBackfillImageContent(data) {
		return nil, "invalid_image_payload"
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 4096 || cfg.Height > 4096 {
		return nil, "invalid_image_dimensions"
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "image_decode_failed"
	}
	w, h := cfg.Width, cfg.Height
	if edge := max(w, h); edge > usageImagePreviewEdge {
		w, h = max(1, w*usageImagePreviewEdge/edge), max(1, h*usageImagePreviewEdge/edge)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	xdraw.BiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	var out bytes.Buffer
	if jpeg.Encode(&out, dst, &jpeg.Options{Quality: 78}) != nil || out.Len() > 192<<10 {
		return nil, "thumbnail_encode_or_size"
	}
	return out.Bytes(), ""
}

func (s *OpenAIGatewayService) LoadUsageImagePreviews(ctx context.Context, record *UsageLog) [][]byte {
	if s == nil || record == nil || record.ID <= 0 {
		return nil
	}
	cache, ok := s.cache.(usageImagePreviewCache)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	previews, err := cache.GetUsageImagePreview(ctx, record)
	if err != nil {
		return nil
	}
	return previews
}
