-- processed_events is platform-events' inbox ledger (inbox.Store), and its
-- schema is now the library's: postgres.MigrateSchema applies
-- inbox.ApplySchema before the domain migrations. 000001 created a
-- differently-shaped table (event_id TEXT, PRIMARY KEY (consumer, event_id),
-- an unused event_type column, index idx_processed_events_cleanup). This
-- migration brings either shape to the library's:
--
--   event_id uuid, consumer text, processed_at timestamptz,
--   PRIMARY KEY (event_id, consumer), idx_processed_events_processed_at.
--
-- On a fresh database inbox.ApplySchema creates the table first and 000001's
-- CREATE TABLE IF NOT EXISTS is skipped, so every step is idempotent.
-- Event ids are UUIDs: inbox.Store refuses any other id, so the cast cannot
-- fail on rows it wrote. Grants from 000001 are kept (same table).

ALTER TABLE processed_events DROP CONSTRAINT IF EXISTS processed_events_pkey;

ALTER TABLE processed_events
    ALTER COLUMN event_id TYPE uuid USING event_id::uuid;

ALTER TABLE processed_events DROP COLUMN IF EXISTS event_type;

ALTER TABLE processed_events
    ADD CONSTRAINT processed_events_pkey PRIMARY KEY (event_id, consumer);

DROP INDEX IF EXISTS idx_processed_events_cleanup;
CREATE INDEX IF NOT EXISTS idx_processed_events_processed_at ON processed_events (processed_at);
