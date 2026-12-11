-- Usuarios del panel de administración y acceso con código por correo.
--   admin.users        quién entra: nombre, alias, correo, tipo (admin | power | basic), foto y estado
--   admin.login_codes  códigos de 6 dígitos (se guarda solo su hash), vencen a los 15 minutos
--   admin.sessions     sesiones abiertas (cookie; se guarda solo el hash del token), vencen a los 5 días

CREATE TABLE admin.users (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    full_name   text NOT NULL CHECK (length(btrim(full_name)) BETWEEN 1 AND 160),
    alias       text NOT NULL CHECK (alias ~ '^[a-zA-Z0-9._-]{3,40}$'),
    email       text NOT NULL CHECK (length(email) BETWEEN 3 AND 254 AND position('@' IN email) > 1),
    user_type   text NOT NULL DEFAULT 'basic' CHECK (user_type IN ('admin', 'power', 'basic')),
    photo       text CHECK (photo IS NULL OR length(photo) <= 700000), -- data URI (imagen reducida)
    active      boolean NOT NULL DEFAULT true,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    last_login_at timestamptz
);
CREATE UNIQUE INDEX users_alias_uq ON admin.users (lower(alias));
CREATE UNIQUE INDEX users_email_uq ON admin.users (lower(email));

CREATE TABLE admin.login_codes (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid NOT NULL REFERENCES admin.users(id) ON DELETE CASCADE,
    code_hash   text NOT NULL,                  -- HMAC-SHA256 del código
    expires_at  timestamptz NOT NULL,
    attempts    integer NOT NULL DEFAULT 0,     -- intentos fallidos (máx. 5)
    used_at     timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX login_codes_user_idx ON admin.login_codes (user_id, created_at DESC);

CREATE TABLE admin.sessions (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid NOT NULL REFERENCES admin.users(id) ON DELETE CASCADE,
    token_hash  text NOT NULL UNIQUE,           -- SHA-256 del token de la cookie
    expires_at  timestamptz NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    revoked_at  timestamptz,
    user_agent  text
);
CREATE INDEX sessions_user_idx ON admin.sessions (user_id) WHERE revoked_at IS NULL;
