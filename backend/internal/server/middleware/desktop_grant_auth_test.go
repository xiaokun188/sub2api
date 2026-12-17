package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

type desktopGrantRepo struct {
	service.APIKeyRepository
	key *service.APIKey
}

func (r *desktopGrantRepo) GetByID(_ context.Context, id int64) (*service.APIKey, error) {
	if id != r.key.ID { return nil, service.ErrAPIKeyNotFound }
	return r.key, nil
}

func (r *desktopGrantRepo) GetByKeyForAuth(_ context.Context, key string) (*service.APIKey, error) {
	if key != r.key.Key { return nil, service.ErrAPIKeyNotFound }
	return r.key, nil
}

func (r *desktopGrantRepo) UpdateLastUsed(context.Context, int64, time.Time) error { return nil }

func TestDesktopGrantDuplicateHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	key := &service.APIKey{ID: 42, UserID: 7, Key: "test-key", Status: service.StatusAPIKeyActive, User: &service.User{ID: 7, Status: service.StatusActive}}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	keys := service.NewAPIKeyService(&desktopGrantRepo{key: key}, nil, nil, nil, nil, nil, cfg)
	authority, err := service.NewDesktopGrantAuthority(client, keys, strings.Repeat("s", 32), time.Hour)
	if err != nil { t.Fatal(err) }
	keys.SetDesktopGrantAuthority(authority)
	sid, err := authority.CreateSession(context.Background(), 7)
	if err != nil { t.Fatal(err) }
	grant, _, err := authority.IssueModelGrant(context.Background(), 7, 42, sid)
	if err != nil { t.Fatal(err) }
	if len(grant) <= service.MaxAPIKeyCredentialBytes { t.Fatal("test grant must exceed the ordinary key limit") }
	r := gin.New()
	r.Use(gin.HandlerFunc(NewAPIKeyAuthMiddleware(keys, nil, cfg)))
	r.POST("/v1/images/generations", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	request := func(auth, duplicate, google string) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
		if auth != "" { req.Header.Set("Authorization", auth) }
		if duplicate != "" { req.Header.Set("x-api-key", duplicate) }
		if google != "" { req.Header.Set("x-goog-api-key", google) }
		r.ServeHTTP(w, req)
		return w.Code
	}
	for _, tc := range []struct { name, auth, duplicate, google string; want int }{
		{"matching grant", "Bearer " + grant, grant, "", http.StatusNoContent},
		{"bearer only", "Bearer " + grant, "", "", http.StatusNoContent},
		{"different duplicate", "Bearer " + grant, grant + "x", "", http.StatusUnauthorized},
		{"duplicate without bearer", "", grant, "", http.StatusUnauthorized},
		{"wrong scheme", "Basic " + grant, grant, "", http.StatusUnauthorized},
		{"ordinary oversized key", "Bearer " + strings.Repeat("x", 129), strings.Repeat("x", 129), "", http.StatusUnauthorized},
		{"oversized desktop grant", "Bearer " + strings.Repeat("icg.v1.x", 300), strings.Repeat("icg.v1.x", 300), "", http.StatusUnauthorized},
		{"oversized google header", "Bearer " + grant, grant, strings.Repeat("x", 129), http.StatusUnauthorized},
		{"invalid signature", "Bearer " + grant + "x", grant + "x", "", http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := request(tc.auth, tc.duplicate, tc.google); got != tc.want { t.Fatalf("status = %d, want %d", got, tc.want) }
		})
	}
	if _, err := authority.RevokeSession(context.Background(), 7, sid); err != nil { t.Fatal(err) }
	if got := request("Bearer " + grant, grant, ""); got != http.StatusUnauthorized { t.Fatalf("revoked session status = %d", got) }
}

func TestDesktopGrantRejectedWithoutAuthorityOrBearer(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{RunMode: config.RunModeSimple}
	keys := service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg)
	for _, tc := range []struct {
		name, header, value string
	}{
		{"no authority", "Authorization", "Bearer icg.v1.fake"},
		{"api key header", "x-api-key", "icg.v1.fake"},
		{"google key header", "x-goog-api-key", "icg.v1.fake"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			r.Use(gin.HandlerFunc(NewAPIKeyAuthMiddleware(keys, nil, cfg)))
			r.GET("/v1/models", func(c *gin.Context) { c.Status(http.StatusOK) })
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
			req.Header.Set(tc.header, tc.value)
			r.ServeHTTP(w, req)
			if w.Code != http.StatusUnauthorized { t.Fatalf("status = %d, body = %s", w.Code, w.Body.String()) }
		})
	}
}
