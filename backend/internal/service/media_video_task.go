package service

import (
	"context"
	"errors"
	"time"
)

var ErrMediaVideoTaskNotFound = errors.New("video task not found")

// MediaVideoTask stores no credentials, prompt, or uploaded image bytes.
type MediaVideoTask struct {
	ID             string        `json:"id"`
	UserID         int64         `json:"user_id"`
	APIKeyID       int64         `json:"api_key_id"`
	AccountID      int64         `json:"account_id"`
	GroupID        *int64        `json:"group_id,omitempty"`
	SubscriptionID *int64        `json:"subscription_id,omitempty"`
	IdempotencyKey string        `json:"idempotency_key,omitempty"`
	PayloadHash    string        `json:"payload_hash"`
	Protocol       string        `json:"protocol"`
	BaseURL        string        `json:"base_url"`
	Model          string        `json:"model"`
	UpstreamModel  string        `json:"upstream_model"`
	UpstreamID     string        `json:"upstream_id,omitempty"`
	Size           string        `json:"size,omitempty"`
	Seconds        int           `json:"seconds,omitempty"`
	Status         string        `json:"status"`
	Error          string        `json:"error,omitempty"`
	OutputURL      string        `json:"output_url,omitempty"`
	OutputTokens   int           `json:"output_tokens,omitempty"`
	Duration       int           `json:"duration,omitempty"`
	CreatedAt      time.Time     `json:"created_at"`
	CompletedAt    *time.Time    `json:"completed_at,omitempty"`
	PricingAt      time.Time     `json:"pricing_at"`
	HoldAmount     float64       `json:"hold_amount,omitempty"`
	UnitCost       CostBreakdown `json:"unit_cost"`
	BillingUnits   string        `json:"billing_units,omitempty"`
	Billed         bool          `json:"billed,omitempty"`
	FinalStatus    string        `json:"final_status,omitempty"`
}

type MediaVideoTaskRepository interface {
	CreateMediaVideoTask(context.Context, *MediaVideoTask) error
	GetMediaVideoTask(context.Context, string, int64, int64) (*MediaVideoTask, error)
	GetMediaVideoTaskByKey(context.Context, string, int64, int64) (*MediaVideoTask, error)
	UpdateMediaVideoTask(context.Context, *MediaVideoTask, time.Duration) error
	ClaimMediaVideoTasks(context.Context, int, time.Duration) ([]*MediaVideoTask, error)
}
