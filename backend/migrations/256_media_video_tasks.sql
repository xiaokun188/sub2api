CREATE TABLE IF NOT EXISTS media_video_tasks (
    task_id VARCHAR(80) PRIMARY KEY,
    user_id BIGINT NOT NULL,
    api_key_id BIGINT NOT NULL,
    account_id BIGINT NOT NULL,
    idempotency_key VARCHAR(200),
    payload_hash VARCHAR(64) NOT NULL,
    status VARCHAR(32) NOT NULL,
    data JSONB NOT NULL,
    next_poll_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    lease_until TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_media_video_idempotency
    ON media_video_tasks(user_id, api_key_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL AND idempotency_key <> '';
CREATE INDEX IF NOT EXISTS idx_media_video_pending
    ON media_video_tasks(next_poll_at) WHERE status IN ('queued','in_progress','settling');
CREATE INDEX IF NOT EXISTS idx_media_video_submitting
    ON media_video_tasks(updated_at) WHERE status = 'submitting';
