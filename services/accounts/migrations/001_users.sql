BEGIN;
SET LOCAL ROLE accounts_owner;

CREATE TABLE IF NOT EXISTS accounts.users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    username text COLLATE "C" NOT NULL,
    password_hash text NOT NULL,
    role text NOT NULL DEFAULT 'user' CHECK (role IN ('user', 'admin')),
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT users_username_normalized CHECK (username = lower(username)),
    CONSTRAINT users_username_format CHECK (username ~ '^[a-z0-9_]{3,32}$'),
    CONSTRAINT users_username_unique UNIQUE (username)
);

GRANT SELECT (id, username, role, created_at), INSERT (username, password_hash)
    ON accounts.users TO accounts_app;

COMMIT;
