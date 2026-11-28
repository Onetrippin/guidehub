BEGIN;
SET LOCAL ROLE accounts_owner;

CREATE TABLE IF NOT EXISTS accounts.sessions (
    token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    user_id uuid NOT NULL REFERENCES accounts.users(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    CONSTRAINT sessions_expiry_after_creation CHECK (expires_at > created_at)
);

CREATE INDEX IF NOT EXISTS sessions_user_id_idx ON accounts.sessions(user_id);

GRANT SELECT (id, username, password_hash, role, created_at) ON accounts.users TO accounts_app;
GRANT SELECT, INSERT ON accounts.sessions TO accounts_app;
GRANT UPDATE (revoked_at) ON accounts.sessions TO accounts_app;

COMMIT;
