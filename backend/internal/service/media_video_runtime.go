package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

func (s *OpenAIGatewayService) MediaVideoStore() MediaVideoTaskRepository {
	return s.mediaVideoRepository
}

func HashMediaVideoRequest(body []byte) string {
	hash := sha256.Sum256(body)
	return hex.EncodeToString(hash[:])
}

// mediaVideoPricingDimensions keeps the provider request intact while freezing a safe reservation.
func mediaVideoPricingDimensions(request *MediaVideoRequest, protocol string) (int, string, error) {
	if IsCanvasEmbedWan3VideoModel(request.Model) {
		resolution, _ := request.Parameters["resolution"].(string)
		resolution = strings.ToLower(strings.TrimSpace(resolution))
		if request.Size != "" || (resolution != "480p" && resolution != "720p" && resolution != "1080p") {
			return 0, "", errors.New("Wan 3 requires a supported resolution and no separate size for pricing")
		}
		if request.Seconds == -1 {
			return 30, resolution, nil
		}
		if request.Seconds < 2 || request.Seconds > 30 {
			return 0, "", errors.New("Wan 3 duration must be 2 to 30 seconds or automatic")
		}
		if request.Seconds < 5 && protocol == MediaProtocolOpenAIVideos && strings.EqualFold(strings.TrimSpace(request.Model), "wan3.0-video") {
			// The compatible upstream can report five billable seconds for shorter requests.
			return 5, resolution, nil
		}
		return request.Seconds, resolution, nil
	}
	if request.Seconds <= 0 || request.Seconds > 600 || (request.Size != "1280x720" && request.Size != "720x1280") {
		return 0, "", errors.New("video size and duration are required for pricing")
	}
	return request.Seconds, "720p", nil
}

// NewMediaVideoTask freezes a conservative balance estimate before submission.
// Only explicitly configured flat prices are accepted, so an unknown model
// cannot fall through to an unrelated model's default pricing.
func (s *OpenAIGatewayService) NewMediaVideoTask(ctx context.Context, request *MediaVideoRequest, account *Account, key *APIKey, sub *UserSubscription, idem string) (*MediaVideoTask, bool, error) {
	if s.mediaVideoRepository == nil || s.usageBillingRepo == nil || key == nil || key.User == nil || key.Group == nil || account == nil {
		return nil, false, errors.New("video task dependencies are unavailable")
	}
	if len(idem) > 200 {
		return nil, false, errors.New("idempotency key is too long")
	}
	hash := sha256.Sum256(request.Body)
	fingerprint := hex.EncodeToString(hash[:])
	if idem != "" {
		old, err := s.mediaVideoRepository.GetMediaVideoTaskByKey(ctx, idem, key.User.ID, key.ID)
		if err == nil {
			if old.PayloadHash != fingerprint {
				return nil, false, errors.New("idempotency key was used for a different request")
			}
			return old, false, nil
		}
		if !errors.Is(err, ErrMediaVideoTaskNotFound) {
			return nil, false, err
		}
	}
	protocol := account.MediaProtocol(request.Model)
	if protocol == "" {
		protocol = account.MediaProtocol(account.GetMappedModel(request.EffectiveRoutingModel()))
	}
	if !isMediaVideoProtocol(protocol) {
		return nil, false, errors.New("selected account has no compatible video protocol for this model")
	}
	if protocol != MediaProtocolOpenAIVideos {
		if _, err := request.nativePayload(protocol, account.GetMappedModel(request.EffectiveRoutingModel())); err != nil {
			return nil, false, err
		}
	}
	billableSeconds, resolution, err := mediaVideoPricingDimensions(request, protocol)
	if err != nil {
		return nil, false, err
	}
	resolved := s.resolveOpenAIChannelPricing(ctx, request.Model, key)
	if resolved == nil || (resolved.Mode != BillingModeVideo && resolved.Mode != BillingModePerRequest && resolved.Mode != BillingModeToken) {
		return nil, false, errors.New("configure explicit video model pricing before submitting")
	}
	if resolved.Mode == BillingModeToken && len(resolved.Intervals) > 0 {
		return nil, false, errors.New("tiered token pricing is not supported for asynchronous video")
	}
	baseMultiplier := s.ResolveUserGroupRateMultiplier(ctx, key.User.ID, key.Group.ID, key.Group.RateMultiplier)
	multiplier, _ := computePeakAwareMultipliers(key, baseMultiplier, time.Now())
	videoMultiplier := resolveVideoRateMultiplier(key, baseMultiplier)
	tokens := UsageTokens{}
	units := float64(billableSeconds)
	unit := "seconds"
	if resolved.Mode == BillingModeToken {
		tokens.OutputTokens = 1
		maxTokens := account.GetCredentialAsInt64("media_video_max_output_tokens")
		if maxTokens <= 0 {
			return nil, false, errors.New("configure media video maximum output tokens for token pricing")
		}
		units, unit = float64(maxTokens), "tokens"
	} else if resolved.Mode == BillingModePerRequest {
		units, unit = 1, "request"
	}
	pricingAt := time.Now().UTC()
	unitMultiplier := videoMultiplier
	if resolved.Mode == BillingModeToken {
		unitMultiplier = multiplier
	}
	cost, err := s.billingService.CalculateCostUnified(CostInput{Ctx: ctx, Model: request.Model, GroupID: key.GroupID, Group: key.Group, Tokens: tokens, RequestCount: 1, UsageUnits: 1, SizeTier: resolution, RateMultiplier: unitMultiplier, PricingAt: pricingAt, Resolver: s.resolver, Resolved: resolved})
	if err != nil || cost == nil || cost.ActualCost < 0 {
		return nil, false, errors.New("cannot calculate video price")
	}
	hold := math.Ceil(cost.ActualCost*units*1e8) / 1e8
	if sub != nil && key.Group.IsSubscriptionType() || s.cfg != nil && s.cfg.RunMode == config.RunModeSimple {
		hold = 0
	}
	task := &MediaVideoTask{ID: "vid_sub2_" + strings.ReplaceAll(uuid.NewString(), "-", ""), UserID: key.User.ID, APIKeyID: key.ID, AccountID: account.ID, GroupID: key.GroupID, IdempotencyKey: idem, PayloadHash: fingerprint, Protocol: protocol, BaseURL: account.GetCredential("base_url"), Model: request.Model, UpstreamModel: account.GetMappedModel(request.EffectiveRoutingModel()), Size: request.Size, Seconds: request.Seconds, Status: "submitting", CreatedAt: pricingAt, PricingAt: pricingAt, HoldAmount: hold, UnitCost: *cost, BillingUnits: unit}
	if IsCanvasEmbedWan3VideoModel(request.Model) {
		task.Size = resolution
	}
	if task.BaseURL == "" && protocol == MediaProtocolOpenAIVideos {
		task.BaseURL = "https://api.openai.com"
	}
	if sub != nil {
		task.SubscriptionID = &sub.ID
	}
	if err := s.mediaVideoRepository.CreateMediaVideoTask(ctx, task); err != nil {
		if idem != "" {
			if old, readErr := s.mediaVideoRepository.GetMediaVideoTaskByKey(ctx, idem, key.User.ID, key.ID); readErr == nil && old.PayloadHash == fingerprint {
				return old, false, nil
			}
		}
		return nil, false, err
	}
	if hold > 0 {
		_, err = s.usageBillingRepo.ReserveBatchImageBalance(ctx, s.mediaVideoHoldCommand(task, BatchImageHoldRequestID(task.ID), 0))
		if err != nil {
			task.Status = "settling"
			task.FinalStatus = "failed"
			task.Error = "insufficient balance or balance reservation failed"
			_ = s.mediaVideoRepository.UpdateMediaVideoTask(ctx, task, 0)
			return nil, false, err
		}
		s.invalidateMediaBalance(ctx, task.UserID)
	}
	return task, true, nil
}

func (s *OpenAIGatewayService) mediaVideoHoldCommand(task *MediaVideoTask, id string, actual float64) *BatchImageBalanceHoldCommand {
	return &BatchImageBalanceHoldCommand{RequestID: id, APIKeyID: task.APIKeyID, UserID: task.UserID, BatchID: task.ID, HoldAmount: task.HoldAmount, ActualAmount: actual, RequestPayloadHash: task.PayloadHash}
}
func (s *OpenAIGatewayService) invalidateMediaBalance(ctx context.Context, userID int64) {
	if s.billingCacheService != nil {
		_ = s.billingCacheService.InvalidateUserBalance(ctx, userID)
	}
}

func (s *OpenAIGatewayService) SubmitMediaVideoTask(ctx context.Context, task *MediaVideoTask, request *MediaVideoRequest, account *Account) error {
	result, err := s.CallMediaVideo(ctx, account, task.BaseURL, task.Protocol, "", request)
	saveCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err != nil {
		var invalid *GrokMediaInputValidationError
		if errors.As(err, &invalid) {
			task.Status = "settling"
			task.FinalStatus = "failed"
			task.Error = invalid.Error()
		} else {
			task.Status = "submission_unknown"
			task.Error = "upstream submission outcome is unknown"
		}
		_ = s.mediaVideoRepository.UpdateMediaVideoTask(saveCtx, task, 0)
		return err
	}
	if result.HTTPStatus < 200 || result.HTTPStatus >= 300 {
		if result.HTTPStatus >= 500 {
			task.Status = "submission_unknown"
		} else {
			task.Status = "settling"
			task.FinalStatus = "failed"
		}
		task.Error = result.Error
		_ = s.mediaVideoRepository.UpdateMediaVideoTask(saveCtx, task, 0)
		return fmt.Errorf("upstream video submission failed with status %d", result.HTTPStatus)
	}
	if result.ID == "" {
		task.Status = "submission_unknown"
		task.Error = "upstream response did not include a task ID"
		_ = s.mediaVideoRepository.UpdateMediaVideoTask(saveCtx, task, 0)
		return errors.New(task.Error)
	}
	task.UpstreamID = result.ID
	task.Status = "queued"
	return s.mediaVideoRepository.UpdateMediaVideoTask(saveCtx, task, 2*time.Second)
}

func (s *OpenAIGatewayService) StartMediaVideoWorker(keys *APIKeyService) {
	if s == nil || s.mediaVideoRepository == nil || keys == nil || s.mediaVideoWorkerCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.mediaVideoWorkerCancel = cancel
	s.mediaVideoWorkerDone = make(chan struct{})
	go func() {
		defer close(s.mediaVideoWorkerDone)
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.runMediaVideoWorker(ctx, keys)
			}
		}
	}()
}

func (s *OpenAIGatewayService) runMediaVideoWorker(ctx context.Context, keys *APIKeyService) {
	tasks, err := s.mediaVideoRepository.ClaimMediaVideoTasks(ctx, 1, 3*time.Minute)
	if err != nil {
		logger.L().Warn("media_video.claim_failed", zap.Error(err))
		return
	}
	for _, task := range tasks {
		if ctx.Err() != nil {
			return
		}
		if err := s.processMediaVideoTask(ctx, keys, task); err != nil {
			logger.L().Warn("media_video.process_failed", zap.String("task_id", task.ID), zap.Error(err))
			_ = s.mediaVideoRepository.UpdateMediaVideoTask(ctx, task, 30*time.Second)
		}
	}
}

func (s *OpenAIGatewayService) processMediaVideoTask(ctx context.Context, keys *APIKeyService, task *MediaVideoTask) error {
	if task.Status == "submitting" {
		task.Status = "submission_unknown"
		task.Error = "submission was interrupted; reconcile with the upstream before retrying"
		return s.mediaVideoRepository.UpdateMediaVideoTask(ctx, task, 0)
	}
	if task.Status == "settling" && task.FinalStatus == "failed" {
		if task.HoldAmount > 0 {
			if _, err := s.usageBillingRepo.ReleaseBatchImageBalance(ctx, s.mediaVideoHoldCommand(task, BatchImageReleaseRequestID(task.ID), 0)); err != nil {
				return err
			}
			s.invalidateMediaBalance(ctx, task.UserID)
		}
		task.Status = "failed"
		return s.mediaVideoRepository.UpdateMediaVideoTask(ctx, task, 0)
	}
	account, err := s.accountRepo.GetByID(ctx, task.AccountID)
	if err != nil {
		return err
	}
	// Older attempts may already have entered settling before the provider
	// supplied billable usage. Resume polling so late usage can be observed.
	if task.Status == "settling" && task.FinalStatus == "completed" && mediaVideoUsageMissing(task) {
		task.Status = "in_progress"
		task.FinalStatus = ""
	}
	if task.Status != "settling" {
		result, err := s.CallMediaVideo(ctx, account, task.BaseURL, task.Protocol, task.UpstreamID, nil)
		if err != nil {
			return err
		}
		if result.HTTPStatus < 200 || result.HTTPStatus >= 300 {
			return fmt.Errorf("video status upstream returned %d", result.HTTPStatus)
		}
		switch result.Status {
		case "succeeded", "success", "completed", "done":
			task.OutputURL = result.URL
			task.OutputTokens = result.OutputTokens
			task.Duration = result.Duration
			if task.Duration <= 0 && task.BillingUnits == "seconds" && task.Protocol == MediaProtocolOpenAIVideos && IsCanvasEmbedWan3VideoModel(task.Model) {
				task.Duration, err = s.probeMediaVideoDuration(ctx, task, account)
				if err != nil {
					task.Status = "in_progress"
					return err
				}
			}
			if mediaVideoUsageMissing(task) {
				task.Status = "in_progress"
				return errors.New("upstream completed the video without billable usage; retrying status")
			}
			task.Status = "settling"
			task.FinalStatus = "completed"
			now := time.Now().UTC()
			task.CompletedAt = &now
		case "failed", "failure", "cancelled", "canceled", "expired":
			task.Status = "settling"
			task.FinalStatus = "failed"
			task.Error = result.Error
		case "queued", "pending", "submitted":
			task.Status = "queued"
		case "running", "processing", "in_progress":
			task.Status = "in_progress"
		default:
			return fmt.Errorf("unrecognized upstream video status %q", result.Status)
		}
		if task.Status != "settling" {
			return s.mediaVideoRepository.UpdateMediaVideoTask(ctx, task, 5*time.Second)
		}
		if err := s.mediaVideoRepository.UpdateMediaVideoTask(ctx, task, 0); err != nil {
			return err
		}
	}
	if task.FinalStatus == "failed" {
		if task.HoldAmount > 0 {
			if _, err := s.usageBillingRepo.ReleaseBatchImageBalance(ctx, s.mediaVideoHoldCommand(task, BatchImageReleaseRequestID(task.ID), 0)); err != nil {
				return err
			}
			s.invalidateMediaBalance(ctx, task.UserID)
		}
		task.Status = "failed"
		return s.mediaVideoRepository.UpdateMediaVideoTask(ctx, task, 0)
	}
	cost, err := mediaVideoSettlementCost(task)
	if err != nil {
		return err
	}
	if keys == nil {
		return errors.New("video task API key service is unavailable")
	}
	key, err := keys.GetByID(ctx, task.APIKeyID)
	if err != nil || key == nil || key.User == nil || key.User.ID != task.UserID {
		return errors.New("video task API key or owner is unavailable")
	}
	var sub *UserSubscription
	if task.SubscriptionID != nil {
		if s.userSubRepo == nil {
			return errors.New("video task subscription repository is unavailable")
		}
		sub, err = s.userSubRepo.GetByIDIncludeDeleted(ctx, *task.SubscriptionID)
		if err != nil {
			return err
		}
	}
	if task.HoldAmount > 0 {
		if cost.ActualCost-task.HoldAmount > 0.00000001 {
			return errors.New("video cost exceeds reserved balance; manual reconciliation required")
		}
		if _, err := s.usageBillingRepo.CaptureBatchImageBalance(ctx, s.mediaVideoHoldCommand(task, BatchImageCaptureRequestID(task.ID), cost.ActualCost)); err != nil {
			return err
		}
		s.invalidateMediaBalance(ctx, task.UserID)
	}
	resolution := "720p"
	if IsCanvasEmbedWan3VideoModel(task.Model) && (task.Size == "480p" || task.Size == "720p" || task.Size == "1080p") {
		resolution = task.Size
	}
	result := &OpenAIForwardResult{RequestID: task.ID, ResponseID: task.ID, Model: task.Model, UpstreamModel: task.UpstreamModel, VideoCount: 1, VideoResolution: resolution, VideoDurationSeconds: task.Duration, ExactVideoDuration: true, Duration: time.Since(task.CreatedAt), Usage: OpenAIUsage{OutputTokens: task.OutputTokens}}
	if err := s.RecordUsage(ctx, &OpenAIRecordUsageInput{Result: result, APIKey: key, User: key.User, Account: account, Subscription: sub, InboundEndpoint: "/v1/videos", PricingAt: task.PricingAt, RequestPayloadHash: task.PayloadHash, APIKeyService: keys, CostOverride: &cost, BalancePrepaid: task.HoldAmount > 0}); err != nil {
		return err
	}
	task.Billed = true
	task.Status = "completed"
	return s.mediaVideoRepository.UpdateMediaVideoTask(ctx, task, 0)
}

func mediaVideoSettlementCost(task *MediaVideoTask) (CostBreakdown, error) {
	units := 1.0
	switch task.BillingUnits {
	case "seconds":
		if task.Duration <= 0 {
			return CostBreakdown{}, errors.New("upstream omitted billable video duration")
		}
		units = float64(task.Duration)
	case "tokens":
		if task.OutputTokens <= 0 {
			return CostBreakdown{}, errors.New("upstream omitted billable output tokens")
		}
		units = float64(task.OutputTokens)
	}
	cost := task.UnitCost
	applyCostBreakdownMultiplier(&cost, units)
	cost.VideoBilledSeconds = 0
	if task.BillingUnits == "seconds" {
		cost.VideoBilledSeconds = task.Duration
	}
	return cost, nil
}

func mediaVideoUsageMissing(task *MediaVideoTask) bool {
	return task != nil && ((task.BillingUnits == "seconds" && task.Duration <= 0) || (task.BillingUnits == "tokens" && task.OutputTokens <= 0))
}
