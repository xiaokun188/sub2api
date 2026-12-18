package handler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/util/urlvalidator"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

func canvasEmbedVideoModelAllowed(authorization, model string) bool {
	parts := strings.SplitN(strings.TrimSpace(authorization), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || !service.IsCanvasEmbedToken(strings.TrimSpace(parts[1])) {
		return true
	}
	return service.IsCanvasEmbedWan3VideoModel(model)
}

func (h *OpenAIGatewayHandler) MediaVideoSubmission(c *gin.Context) {
	key, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || key == nil {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid user")
		return
	}
	store := h.gatewayService.MediaVideoStore()
	if store == nil {
		h.errorResponse(c, http.StatusServiceUnavailable, "api_error", "Video task storage is unavailable")
		return
	}
	writeMediaVideoSubmission(c, store, subject.UserID, key.ID)
}

func writeMediaVideoSubmission(c *gin.Context, store service.MediaVideoTaskRepository, userID, keyID int64) {
	id := c.Param("submission_id")
	if id == "" || len(id) > 200 || strings.TrimSpace(id) != id {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": "Invalid submission ID"}})
		return
	}
	task, err := store.GetMediaVideoTaskByKey(c.Request.Context(), id, userID, keyID)
	if errors.Is(err, service.ErrMediaVideoTaskNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "Video submission not found"}})
		return
	}
	if err != nil || task == nil || task.UserID != userID || task.APIKeyID != keyID || task.IdempotencyKey != id || task.ID == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "api_error", "message": "Video task storage is unavailable"}})
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": task.ID, "submission_status": "accepted"})
}

func writeMediaVideoNoAccount(c *gin.Context) {
	c.JSON(http.StatusServiceUnavailable, gin.H{"submission_status": "not_sent", "reason_code": "video_no_eligible_account", "error": gin.H{"type": "api_error", "message": "No available compatible video accounts"}})
}

// MediaVideo creates and looks up OpenAI-shaped tasks while leaving legacy Grok
// request IDs on their original route.
func (h *OpenAIGatewayHandler) MediaVideo(c *gin.Context) {
	if c.Request.Method == http.MethodPost {
		h.createMediaVideo(c)
		return
	}
	id := strings.TrimSpace(c.Param("request_id"))
	if !strings.HasPrefix(id, "vid_sub2_") {
		if strings.HasSuffix(c.Request.URL.Path, "/content") {
			h.GrokVideoContent(c)
		} else {
			h.GrokVideoStatus(c)
		}
		return
	}
	key, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || key == nil {
		h.errorResponse(c, 401, "authentication_error", "Invalid API key")
		return
	}
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		h.errorResponse(c, 401, "authentication_error", "Invalid user")
		return
	}
	store := h.gatewayService.MediaVideoStore()
	if store == nil {
		h.errorResponse(c, 503, "api_error", "Video task storage is unavailable")
		return
	}
	task, err := store.GetMediaVideoTask(c.Request.Context(), id, subject.UserID, key.ID)
	if err != nil {
		if errors.Is(err, service.ErrMediaVideoTaskNotFound) {
			h.errorResponse(c, 404, "not_found_error", "Video not found")
		} else {
			h.errorResponse(c, 503, "api_error", "Video task storage is unavailable")
		}
		return
	}
	if strings.HasSuffix(c.Request.URL.Path, "/content") {
		if task.Status != "completed" {
			h.errorResponse(c, 409, "invalid_request_error", "Video content is not ready")
			return
		}
		if task.OutputURL == "" && task.Protocol == service.MediaProtocolOpenAIVideos {
			resp, err := h.gatewayService.OpenMediaVideoContent(c.Request.Context(), task)
			if err != nil {
				fields := []zap.Field{zap.String("task_id", task.ID)}
				var statusErr *service.MediaVideoContentStatusError
				if errors.As(err, &statusErr) {
					fields = append(fields, zap.Int("upstream_status", statusErr.StatusCode))
				} else {
					fields = append(fields, zap.String("failure_category", "upstream_transport_or_configuration"))
				}
				logger.L().Warn("media_video.content_fetch_failed", fields...)
				h.errorResponse(c, 502, "upstream_error", "Video content is unavailable")
				return
			}
			defer resp.Body.Close()
			c.DataFromReader(resp.StatusCode, resp.ContentLength, resp.Header.Get("Content-Type"), resp.Body, nil)
			return
		}
		parsed, err := url.Parse(task.OutputURL)
		if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Host == "" || urlvalidator.IsBlockedHost(parsed.Hostname()) {
			h.errorResponse(c, 502, "upstream_error", "Video result URL is unavailable")
			return
		}
		c.Redirect(http.StatusTemporaryRedirect, parsed.String())
		return
	}
	writeMediaVideoTask(c, task)
}

func writeMediaVideoTask(c *gin.Context, task *service.MediaVideoTask) {
	status := task.Status
	switch status {
	case "submitting":
		status = "queued"
	case "settling":
		status = "in_progress"
	case "submission_unknown":
		status = "in_progress"
	}
	response := gin.H{"id": task.ID, "object": "video", "created_at": task.CreatedAt.Unix(), "model": task.Model, "status": status, "seconds": strconv.Itoa(task.Seconds), "size": task.Size}
	if task.CompletedAt != nil {
		response["completed_at"] = task.CompletedAt.Unix()
	}
	if task.Error != "" {
		response["error"] = gin.H{"code": "video_task_error", "message": task.Error}
	}
	if status == "queued" || status == "in_progress" {
		c.Header("openai-poll-after-ms", "5000")
	}
	c.JSON(http.StatusOK, response)
}

func (h *OpenAIGatewayHandler) createMediaVideo(c *gin.Context) {
	key, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || key == nil {
		h.errorResponse(c, 401, "authentication_error", "Invalid API key")
		return
	}
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		h.errorResponse(c, 401, "authentication_error", "Invalid user")
		return
	}
	log := requestLogger(c, "handler.openai_gateway.media_video", zap.Int64("user_id", subject.UserID), zap.Int64("api_key_id", key.ID))
	if !h.ensureResponsesDependencies(c, log) {
		return
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 32<<20+1))
	if err != nil || len(body) > 32<<20 {
		h.errorResponse(c, 413, "invalid_request_error", "Video request exceeds size limit")
		return
	}
	request, err := service.ParseMediaVideoRequest(c.GetHeader("Content-Type"), body)
	if err != nil {
		h.errorResponse(c, 400, "invalid_request_error", err.Error())
		return
	}

	if !canvasEmbedVideoModelAllowed(c.GetHeader("Authorization"), request.Model) {
		h.errorResponse(c, 403, "permission_error", "Canvas embed grants only support Wan 3.0/Prime video generation")
		return
	}
	mapping, _ := h.gatewayService.ResolveChannelMappingAndRestrict(c.Request.Context(), key.GroupID, request.Model)
	request.RoutingModel = mapping.MappedModel
	if resolved, ok := service.ResolvedUpstreamModelFromContext(c.Request.Context()); ok {
		request.RoutingModel = resolved
	}
	if !service.GroupAllowsImageGeneration(key.Group) {
		h.errorResponse(c, 403, "permission_error", service.ImageGenerationPermissionMessage())
		return
	}
	inputImages := make([]string, 0, len(request.Media)+1)
	if request.Reference != "" {
		inputImages = append(inputImages, request.Reference)
	}
	for _, media := range request.Media {
		if media.Type == "reference_image" || media.Type == "first_frame" || media.Type == "last_frame" {
			inputImages = append(inputImages, media.URL)
		}
	}
	if decision := h.checkSecurityAudit(c, log, key, subject, service.ContentModerationProtocolOpenAIImages, request.Model, service.GrokMediaRequestInfo{Prompt: request.Prompt, InputImageURLs: inputImages}.ModerationBody()); decision != nil && !decision.AllowNextStage {
		h.openAISecurityAuditError(c, decision)
		return
	}
	streamStarted := false
	release, acquired := h.acquireResponsesUserSlot(c, subject.UserID, subject.Concurrency, false, &streamStarted, log)
	if !acquired {
		return
	}
	if release != nil {
		defer release()
	}
	sub, _ := middleware.GetSubscriptionFromContext(c)
	if err := h.billingCacheService.CheckBillingEligibility(c.Request.Context(), key.User, key, key.Group, sub, service.QuotaPlatform(c.Request.Context(), key)); err != nil {
		status, code, message, _ := billingErrorDetails(err)
		h.errorResponse(c, status, code, message)
		return
	}
	store := h.gatewayService.MediaVideoStore()
	if store == nil {
		h.errorResponse(c, 503, "api_error", "Video task storage is unavailable")
		return
	}
	idem := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if idem != "" {
		old, err := store.GetMediaVideoTaskByKey(c.Request.Context(), idem, subject.UserID, key.ID)
		if err == nil {
			if old.PayloadHash != service.HashMediaVideoRequest(body) {
				h.errorResponse(c, 409, "invalid_request_error", "Idempotency key was used for a different request")
				return
			}
			writeMediaVideoTask(c, old)
			return
		}
		if !errors.Is(err, service.ErrMediaVideoTaskNotFound) {
			h.errorResponse(c, 503, "api_error", "Video task storage is unavailable")
			return
		}
	}
	ctx := service.WithOpenAIProfitControlSuppressed(c.Request.Context())
	excluded := map[int64]struct{}{}
	var account *service.Account
	var releaseAccount func()
	for attempts := 0; attempts < 20; attempts++ {
		selection, _, selectErr := h.gatewayService.SelectAccountWithSchedulerForCapability(ctx, key.GroupID, "", h.gatewayService.GenerateExplicitSessionHash(c, body), request.EffectiveRoutingModel(), excluded, service.OpenAIUpstreamTransportHTTPSSE, service.OpenAIEndpointCapabilityMediaVideo, false, false, false, service.PlatformOpenAI)
		if selectErr != nil || selection == nil || selection.Account == nil {
			break
		}
		candidate := selection.Account
		protocol := candidate.MediaProtocol(request.Model)
		if protocol == "" {
			protocol = candidate.MediaProtocol(candidate.GetMappedModel(request.EffectiveRoutingModel()))
		}
		if protocol != service.MediaProtocolOpenAIVideos && protocol != service.MediaProtocolDashScopeVideo && protocol != service.MediaProtocolSeedance {
			if selection.ReleaseFunc != nil {
				selection.ReleaseFunc()
			}
			excluded[candidate.ID] = struct{}{}
			continue
		}
		if rejectSelectedAccountIfModerated(c, candidate.ID, selectionReleaseFunc(selection), h.openAISecurityAuditError) {
			return
		}
		var slot openAISlotAcquireResult
		releaseAccount, slot = h.acquireResponsesAccountSlot(c, key.GroupID, "", selection, false, &streamStarted, log)
		if slot != openAISlotAcquireOK {
			return
		}
		account = candidate
		break
	}
	if account == nil {
		writeMediaVideoNoAccount(c)
		return
	}
	if releaseAccount != nil {
		defer releaseAccount()
	}
	task, created, err := h.gatewayService.NewMediaVideoTask(ctx, request, account, key, sub, idem)
	if err != nil {
		h.errorResponse(c, 400, "invalid_request_error", err.Error())
		return
	}
	if created {
		if err := h.gatewayService.SubmitMediaVideoTask(ctx, task, request, account); err != nil {
			log.Warn("media_video.submit_failed", zap.String("task_id", task.ID), zap.Error(err))
			writeMediaVideoTask(c, task)
			return
		}
	}
	writeMediaVideoTask(c, task)
}

func (h *OpenAIGatewayHandler) writeUsageVideoResult(ctx context.Context, c *gin.Context, record *service.UsageLog, id string) bool {
	if h.gatewayService == nil || h.gatewayService.MediaVideoStore() == nil {
		return false
	}
	task, err := h.gatewayService.MediaVideoStore().GetMediaVideoTask(ctx, id, record.UserID, record.APIKeyID)
	if err != nil || task == nil || task.ID != id || task.UserID != record.UserID || task.APIKeyID != record.APIKeyID || task.Status != "completed" {
		return false
	}
	resp, err := h.gatewayService.OpenUsageVideoContent(ctx, task)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK && writeUsageResultMedia(c, resp.Body, resp.ContentLength, resp.Header.Get("Content-Type"), true)
}
