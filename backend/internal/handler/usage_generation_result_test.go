package handler

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type usageGenerationLogRepo struct {
	service.UsageLogRepository
	lookups int
	record  *service.UsageLog
}

func (r *usageGenerationLogRepo) GetByID(_ context.Context, id int64) (*service.UsageLog, error) {
	r.lookups++
	if r.record != nil {
		return r.record, nil
	}
	return &service.UsageLog{ID: id, UserID: 7, APIKeyID: 13, RequestID: service.BatchImageCaptureRequestID("batch-own"), ImageCount: 1}, nil
}

type usageGenerationBatchRepo struct {
	service.BatchImageRepository
	lookups int
}

func (r *usageGenerationBatchRepo) GetBatchImageJobByBatchIDForOwner(_ context.Context, userID, apiKeyID int64, batchID string) (*service.BatchImageJob, error) {
	r.lookups++
	if userID != 7 || apiKeyID != 13 || batchID != "batch-own" {
		return nil, service.ErrBatchImageNotReady
	}
	return &service.BatchImageJob{BatchID: batchID, Status: service.BatchImageJobStatusCompleted}, nil
}

func (r *usageGenerationBatchRepo) ListBatchImageItemsForOwner(_ context.Context, userID, apiKeyID int64, batchID string, _ service.BatchImageItemFilter) ([]*service.BatchImageItem, error) {
	if userID != 7 || apiKeyID != 13 || batchID != "batch-own" {
		return nil, service.ErrBatchImageNotReady
	}
	return []*service.BatchImageItem{{CustomID: "item-own", Status: service.BatchImageItemStatusSuccess, ImageCount: 2}}, nil
}

func TestUsageGenerationResultRequiresOwnedUsageRecord(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		userID               int64
		status, usage, media int
	}{
		{"no session", 0, http.StatusUnauthorized, 0, 0},
		{"different user", 8, http.StatusNotFound, 1, 0},
		{"owner", 7, http.StatusOK, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			usageRepo, batchRepo := &usageGenerationLogRepo{}, &usageGenerationBatchRepo{}
			h := NewUsageHandler(service.NewUsageService(usageRepo, nil, nil, nil), nil, nil, nil, nil)
			images := NewBatchImageHandler(&service.BatchImagePublicService{Repo: batchRepo}, &service.BatchImageDownloadService{}, nil)
			engine := gin.New()
			engine.GET("/usage/:id/result", func(c *gin.Context) {
				if tc.userID != 0 {
					c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: tc.userID})
				}
			}, h.GenerationResult(nil, images, false))
			out := httptest.NewRecorder()
			engine.ServeHTTP(out, httptest.NewRequest(http.MethodGet, "/usage/5/result?item=another-batch", nil))
			require.Equal(t, tc.status, out.Code)
			require.Equal(t, tc.usage, usageRepo.lookups)
			require.Equal(t, tc.media, batchRepo.lookups)
			if tc.status == http.StatusOK {
				require.Contains(t, out.Body.String(), `"item":"item-own","count":2`)
				require.NotContains(t, out.Body.String(), "batch-own")
				require.Equal(t, "private, no-store", out.Header().Get("Cache-Control"))
			}
		})
	}
}

func TestAdminUsageGenerationResultRequiresAdminSession(t *testing.T) {
	for _, tc := range []struct {
		name, role, auth string
		principal        *adminaccess.Principal
		status           int
	}{
		{"no session", "", "", nil, http.StatusUnauthorized},
		{"ordinary user", "user", service.AuditAuthMethodJWT, nil, http.StatusForbidden},
		{"unknown method", service.RoleAdmin, "", nil, http.StatusForbidden},
		{"management key", service.RoleAdmin, service.AuditAuthMethodAdminAPIKey, nil, http.StatusForbidden},
		{"restricted key", service.RoleAdmin, service.AuditAuthMethodAdminAPIKey, &adminaccess.Principal{}, http.StatusForbidden},
		{"full access key", service.RoleAdmin, service.AuditAuthMethodAdminAPIKey, &adminaccess.Principal{Policy: adminaccess.Policy{FullAccess: true}}, http.StatusForbidden},
		{"admin session", service.RoleAdmin, service.AuditAuthMethodJWT, nil, http.StatusOK},
	} {
		for _, content := range []bool{false, true} {
			name, path := tc.name+"/metadata", "/admin/usage/5/result"
			if content {
				name, path = tc.name+"/content", path+"/content"
			}
			t.Run(name, func(t *testing.T) {
				endpoint := EndpointImagesGenerations
				repo := &usageGenerationLogRepo{record: &service.UsageLog{ID: 5, UserID: 7, APIKeyID: 13, ImageCount: 1, InboundEndpoint: &endpoint}}
				cache := &usageImagePreviewTestCache{previews: [][]byte{[]byte("fixture-jpeg")}}
				gateway := &OpenAIGatewayHandler{gatewayService: service.NewOpenAIGatewayService(nil, repo, nil, nil, nil, nil, cache, &config.Config{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)}
				h := NewUsageHandler(service.NewUsageService(repo, nil, nil, nil), nil, nil, nil, nil)
				engine := gin.New()
				engine.GET(path, func(c *gin.Context) {
					c.Params = gin.Params{{Key: "id", Value: "5"}}
					if tc.role != "" {
						c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 8})
						c.Set(string(middleware.ContextKeyUserRole), tc.role)
						c.Set("auth_method", tc.auth)
					}
					if tc.principal != nil {
						c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), tc.principal))
					}
				}, h.AdminGenerationResult(gateway, nil, content))
				out := httptest.NewRecorder()
				engine.ServeHTTP(out, httptest.NewRequest(http.MethodGet, path, nil))
				require.Equal(t, tc.status, out.Code)
				if tc.status != http.StatusOK {
					require.Zero(t, repo.lookups)
					require.Zero(t, cache.loaded)
					return
				}
				require.Equal(t, 1, repo.lookups)
				require.Equal(t, 1, cache.loaded)
				require.Equal(t, "private, no-store", out.Header().Get("Cache-Control"))
				if content {
					require.Equal(t, "image/jpeg", out.Header().Get("Content-Type"))
					require.Equal(t, "fixture-jpeg", out.Body.String())
				} else {
					require.Contains(t, out.Body.String(), `"count":1`)
				}
			})
		}
	}
}

func TestUsageGenerationResultAllowsMediaOnly(t *testing.T) {
	for _, tc := range []struct {
		mime    string
		video   bool
		size    int64
		allowed bool
	}{
		{"image/png", false, 1, true},
		{"video/mp4", true, 1, true},
		{"image/svg+xml", false, 1, false},
		{"text/html", true, 1, false},
		{"video/mp4", true, 64<<20 + 1, false},
	} {
		out := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(out)
		require.Equal(t, tc.allowed, writeUsageResultMedia(c, strings.NewReader("x"), tc.size, tc.mime, tc.video))
		if tc.allowed {
			require.Equal(t, "nosniff", out.Header().Get("X-Content-Type-Options"))
			require.Equal(t, "x", out.Body.String())
		} else {
			require.Empty(t, out.Body.String())
		}
	}
}

type usageImagePreviewTestCache struct {
	service.GatewayCache
	saved    chan usageImagePreviewSaved
	loaded   int
	previews [][]byte
}

type usageImagePreviewSaved struct {
	record   service.UsageLog
	previews [][]byte
	ttl      time.Duration
}

func (c *usageImagePreviewTestCache) SetUsageImagePreview(_ context.Context, record *service.UsageLog, previews [][]byte, ttl time.Duration) error {
	c.saved <- usageImagePreviewSaved{*record, previews, ttl}
	return nil
}

func (c *usageImagePreviewTestCache) GetUsageImagePreview(_ context.Context, _ *service.UsageLog) ([][]byte, error) {
	c.loaded++
	return c.previews, nil
}

func (r *usageGenerationLogRepo) Create(_ context.Context, record *service.UsageLog) (bool, error) {
	if r.record != nil {
		*record = *r.record
		return false, nil
	}
	record.ID = 5
	r.record = record
	return true, nil
}

type usageImagePreviewUpstream struct {
	service.HTTPUpstream
	result string
	png    []byte
}

func (u *usageImagePreviewUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	header := make(http.Header)
	var body io.Reader
	switch {
	case req.Method == http.MethodPost && req.URL.Path == "/v1/images/generations":
		header.Set("Content-Type", "application/json")
		header.Set("X-Request-Id", "sync-request")
		body = strings.NewReader(u.result)
	case req.Method == http.MethodGet && req.URL.String() == "https://cdn.example.com/result.png":
		header.Set("Content-Type", "image/png")
		body = bytes.NewReader(u.png)
	default:
		return nil, errors.New("unexpected image fixture request")
	}
	return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(body)}, nil
}

func TestUsageGenerationResultSyncImage(t *testing.T) {
	var pngImage bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 1000, 500))
	img.Set(0, 0, color.White)
	require.NoError(t, png.Encode(&pngImage, img))
	require.NotZero(t, pngImage.Len()%3, "fixture must require Base64 padding after download")
	body := `{"data":[{"url":"https://cdn.example.com/result.png"}]}`
	upstream := &usageImagePreviewUpstream{result: body, png: pngImage.Bytes()}
	repo := &usageGenerationLogRepo{}
	cache := &usageImagePreviewTestCache{saved: make(chan usageImagePreviewSaved, 1)}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	cfg.Gateway.ImageNonstreamKeepaliveInterval = 1
	account := service.Account{
		ID: 11, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true,
		Credentials: map[string]any{"api_key": "fixture", "base_url": "https://upstream.example.com/v1"},
	}
	accounts := &openAIWSFailoverHandlerAccountRepoStub{accounts: []service.Account{account}}
	gateway := service.NewOpenAIGatewayService(
		accounts, repo, nil, nil, nil, nil, cache, cfg, nil, nil,
		service.NewBillingService(cfg, nil), nil, nil, upstream, &service.DeferredService{},
		nil, nil, nil, nil, nil, nil, nil,
	)
	billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	g := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), billing, service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg)
	groupID := int64(1)
	key := &service.APIKey{ID: 13, GroupID: &groupID, Group: &service.Group{ID: 1, Platform: service.PlatformOpenAI, AllowImageGeneration: true}, User: &service.User{ID: 7}}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), key)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
	})
	router.POST(EndpointImagesGenerations, g.Images)
	out := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, EndpointImagesGenerations, strings.NewReader(`{"model":"gpt-image-2.5","prompt":"fixture"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(out, req)
	require.Equal(t, http.StatusOK, out.Code, out.Body.String())
	require.Equal(t, body, strings.TrimSpace(out.Body.String()))
	select {
	case stored := <-cache.saved:
		require.Equal(t, int64(5), stored.record.ID)
		require.Equal(t, "sync-request", stored.record.RequestID)
		require.Equal(t, 24*time.Hour, stored.ttl)
		require.Len(t, stored.previews, 1)
		cache.previews = stored.previews
	case <-time.After(3 * time.Second):
		t.Fatal("preview was not saved")
	}

	preview, reason := gateway.CaptureUsageImagePreview([]byte(body))
	require.Empty(t, reason)
	require.NotNil(t, preview)
	defer preview.Discard()
	require.NoError(t, gateway.RecordUsage(context.Background(), &service.OpenAIRecordUsageInput{
		Result:          &service.OpenAIForwardResult{RequestID: "sync-request", Model: "gpt-image-2.5", ImageEndpoint: true, ImageCount: 1, ImageSize: "1K"},
		ImagePreview:    preview,
		APIKey:          key,
		User:            key.User,
		Account:         &account,
		InboundEndpoint: EndpointImagesGenerations,
	}))
	// The duplicate usage row must not consume the new preview's slot.
	preview.Discard()
	select {
	case <-cache.saved:
		t.Fatal("duplicate usage record replaced the preview")
	default:
	}

	h := NewUsageHandler(service.NewUsageService(repo, nil, nil, nil), nil, nil, nil, nil)
	for _, tc := range []struct {
		name, path string
		user       int64
		status     int
		reads      int
	}{
		{"different user", "/usage/5/result/content", 8, http.StatusNotFound, 0},
		{"metadata", "/usage/5/result", 7, http.StatusOK, 1},
		{"content", "/usage/5/result/content?index=0", 7, http.StatusOK, 1},
		{"invalid index", "/usage/5/result/content?index=1", 7, http.StatusNotFound, 1},
		{"missing preview", "/usage/5/result/content", 7, http.StatusNotFound, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "missing preview" {
				cache.previews = nil
			}
			cache.loaded = 0
			engine := gin.New()
			engine.Use(func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: tc.user})
			})
			engine.GET("/usage/:id/result", h.GenerationResult(g, nil, false))
			engine.GET("/usage/:id/result/content", h.GenerationResult(g, nil, true))
			out := httptest.NewRecorder()
			engine.ServeHTTP(out, httptest.NewRequest(http.MethodGet, tc.path, nil))
			require.Equal(t, tc.status, out.Code)
			require.Equal(t, tc.reads, cache.loaded)
			require.Equal(t, "private, no-store", out.Header().Get("Cache-Control"))
			if tc.name == "metadata" {
				require.Contains(t, out.Body.String(), `"count":1`)
			}
			if tc.name == "content" {
				require.Equal(t, "image/jpeg", out.Header().Get("Content-Type"))
				bounds, _, err := image.DecodeConfig(out.Body)
				require.NoError(t, err)
				require.Equal(t, [2]int{768, 384}, [2]int{bounds.Width, bounds.Height})
			}
		})
	}
}
