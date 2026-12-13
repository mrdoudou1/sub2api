-- Keep binaries and full replay settings out of the list index.
CREATE TABLE IF NOT EXISTS studio_generations (
    id uuid PRIMARY KEY,
    user_id bigint NOT NULL REFERENCES users(id),
    request_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('gpt', 'grok', 'video')),
    summary jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id, request_id)
);
CREATE INDEX IF NOT EXISTS studio_user_time_idx ON studio_generations(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS studio_time_idx ON studio_generations(created_at DESC);
