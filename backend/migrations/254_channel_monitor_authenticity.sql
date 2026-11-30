ALTER TABLE channel_monitors
    ADD COLUMN IF NOT EXISTS authenticity_enabled boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS authenticity_every_n integer NOT NULL DEFAULT 10,
    ADD COLUMN IF NOT EXISTS authenticity_models jsonb NOT NULL DEFAULT '[]'::jsonb;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'channel_monitors_authenticity_every_n_valid'
          AND conrelid = 'channel_monitors'::regclass
    ) THEN
        ALTER TABLE channel_monitors
            ADD CONSTRAINT channel_monitors_authenticity_every_n_valid
            CHECK (authenticity_every_n >= 5 AND authenticity_every_n <= 1000);
    END IF;
END $$;

CREATE TABLE IF NOT EXISTS channel_monitor_authenticity_checks (
    id BIGSERIAL PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at TIMESTAMPTZ,
    monitor_id BIGINT NOT NULL REFERENCES channel_monitors(id) ON DELETE CASCADE,
    model VARCHAR(200) NOT NULL,
    verdict VARCHAR(20) NOT NULL CHECK (verdict IN ('authentic', 'suspicious', 'counterfeit', 'unknown')),
    score INTEGER NOT NULL CHECK (score >= 0 AND score <= 100),
    signals JSONB NOT NULL DEFAULT '[]'::jsonb,
    latency_ms INTEGER,
    cost NUMERIC(20,10) NOT NULL DEFAULT 0,
    checked_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS channel_monitor_authenticity_monitor_model_checked
    ON channel_monitor_authenticity_checks (monitor_id, model, checked_at DESC);
CREATE INDEX IF NOT EXISTS channel_monitor_authenticity_checked_at
    ON channel_monitor_authenticity_checks (checked_at);
