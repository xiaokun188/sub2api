package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

type submissionTestStore struct {
	service.MediaVideoTaskRepository
	task *service.MediaVideoTask
	err error
	lookups int
}

func (s *submissionTestStore) GetMediaVideoTaskByKey(_ context.Context, id string, userID, keyID int64) (*service.MediaVideoTask, error) {
	s.lookups++
	if s.err != nil { return nil, s.err }
	if s.task == nil || s.task.IdempotencyKey != id || s.task.UserID != userID || s.task.APIKeyID != keyID { return nil, service.ErrMediaVideoTaskNotFound }
	return s.task, nil
}

func TestMediaVideoSubmissionLookup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := &submissionTestStore{task: &service.MediaVideoTask{ID: "vid_sub2_original", IdempotencyKey: "submission-1", UserID: 7, APIKeyID: 42}}
	lookup := func(id string, userID, keyID int64) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/video-submissions/" + id, nil)
		c.Params = gin.Params{{Key: "submission_id", Value: id}}
		writeMediaVideoSubmission(c, store, userID, keyID)
		return w
	}
	w := lookup("submission-1", 7, 42)
	var response struct { ID string `json:"id"`; Status string `json:"submission_status"` }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.ID != "vid_sub2_original" || response.Status != "accepted" { t.Fatalf("unexpected response: %d %s", w.Code, w.Body.String()) }
	for _, identity := range [][2]int64{{8, 42}, {7, 43}} {
		if w = lookup("submission-1", identity[0], identity[1]); w.Code != http.StatusNotFound { t.Fatalf("cross-account or key lookup: %d", w.Code) }
	}
	if w = lookup("missing", 7, 42); w.Code != http.StatusNotFound { t.Fatalf("missing submission: %d", w.Code) }
	store.err = errors.New("storage offline")
	if w = lookup("submission-1", 7, 42); w.Code != http.StatusServiceUnavailable { t.Fatalf("storage failure: %d", w.Code) }
	before := store.lookups
	if w = lookup("", 7, 42); w.Code != http.StatusBadRequest || store.lookups != before { t.Fatalf("empty submission: %d", w.Code) }
}

func TestMediaVideoSubmissionRequiresIdentity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, withKey := range []bool{false, true} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/video-submissions/submission-1", nil)
		if withKey { c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 42}) }
		(&OpenAIGatewayHandler{}).MediaVideoSubmission(c)
		if w.Code != http.StatusUnauthorized { t.Fatalf("withKey=%v: status=%d", withKey, w.Code) }
	}
}

func TestMediaVideoNoAccountIsExplicitlyNotSent(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	writeMediaVideoNoAccount(c)
	var body struct { Status string `json:"submission_status"`; Reason string `json:"reason_code"` }
	if w.Code != http.StatusServiceUnavailable || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Status != "not_sent" || body.Reason != "video_no_eligible_account" { t.Fatalf("unexpected response: %d %s", w.Code, w.Body.String()) }
}
