-- Restores 000001's shape of processed_events. inbox.ApplySchema's own
-- tracking table is left as is; migrate it down separately if needed.

ALTER TABLE processed_events DROP CONSTRAINT IF EXISTS processed_events_pkey;

ALTER TABLE processed_events
    ALTER COLUMN event_id TYPE text USING event_id::text;

ALTER TABLE processed_events
    ADD COLUMN IF NOT EXISTS event_type TEXT NOT NULL DEFAULT '';

ALTER TABLE processed_events
    ADD CONSTRAINT processed_events_pkey PRIMARY KEY (consumer, event_id);

DROP INDEX IF EXISTS idx_processed_events_processed_at;
CREATE INDEX IF NOT EXISTS idx_processed_events_cleanup ON processed_events (processed_at);
