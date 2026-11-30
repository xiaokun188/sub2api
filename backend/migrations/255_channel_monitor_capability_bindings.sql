-- Explicitly associate saved active-probe results with a V2 platform/group.
ALTER TABLE channel_monitor_v2_config
    ADD COLUMN IF NOT EXISTS authenticity_bindings JSONB NOT NULL DEFAULT '[]'::jsonb;
