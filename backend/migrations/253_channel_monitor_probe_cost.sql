-- Persist usage and standard-price cost reported by active channel monitor probes.
ALTER TABLE channel_monitor_histories
    ADD COLUMN IF NOT EXISTS input_tokens integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS output_tokens integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS cache_creation_tokens integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS cache_read_tokens integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS cost numeric(20,10) NOT NULL DEFAULT 0;

ALTER TABLE channel_monitor_daily_rollups
    ADD COLUMN IF NOT EXISTS sum_input_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS sum_output_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS sum_cost numeric(20,10) NOT NULL DEFAULT 0;
