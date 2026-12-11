-- Módulos que se venden (catálogo) y su asignación a clientes con licencia.
--
--   admin.modules         catálogo: código (el mismo de profile.modules en la base del cliente,
--                         p.ej. "hse"), nombre y costos por plazo (3 meses, 6 meses, 1 año)
--   admin.client_modules  asignaciones: cliente, módulo, plazo, precio acordado, vigencia y el
--                         token de licencia (token_admin) que también se escribe en la base del
--                         cliente (profile.modules.token_admin / expires_at)

CREATE TABLE admin.modules (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code        text NOT NULL CHECK (code ~ '^[a-z][a-z0-9_]{1,30}$'),
    name        text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 120),
    description text CHECK (description IS NULL OR length(description) <= 500),
    currency    text NOT NULL DEFAULT 'USD' CHECK (currency ~ '^[A-Z]{3}$'),
    price_3m    numeric(12,2) CHECK (price_3m IS NULL OR price_3m >= 0),
    price_6m    numeric(12,2) CHECK (price_6m IS NULL OR price_6m >= 0),
    price_12m   numeric(12,2) CHECK (price_12m IS NULL OR price_12m >= 0),
    active      boolean NOT NULL DEFAULT true,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX modules_code_uq ON admin.modules (code);

INSERT INTO admin.modules (code, name, description)
VALUES ('hse', 'Módulo HSE', 'Seguridad, salud y ambiente: incidentes, acciones, auditorías, inspecciones, permisos de trabajo y cursos.')
ON CONFLICT DO NOTHING;

CREATE TABLE admin.client_modules (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    client_id   uuid NOT NULL REFERENCES admin.clients(id) ON DELETE RESTRICT,
    module_id   uuid NOT NULL REFERENCES admin.modules(id) ON DELETE RESTRICT,
    term        text NOT NULL CHECK (term IN ('3m', '6m', '12m')),
    price       numeric(12,2) NOT NULL CHECK (price >= 0), -- precio acordado con el cliente
    currency    text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    starts_at   timestamptz NOT NULL,
    expires_at  timestamptz NOT NULL,
    token_admin text NOT NULL,                 -- token de licencia (el mismo de la base del cliente)
    db_host     text,                          -- servidor de la base del cliente (sin credenciales), referencia
    notes       text CHECK (notes IS NULL OR length(notes) <= 1000),
    revoked_at  timestamptz,
    created_by  uuid REFERENCES admin.users(id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CHECK (expires_at > starts_at)
);
CREATE INDEX client_modules_client_idx ON admin.client_modules (client_id, created_at DESC);
CREATE UNIQUE INDEX client_modules_token_uq ON admin.client_modules (token_admin);
