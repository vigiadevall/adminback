-- Clientes de la plataforma.
--   contacts: arreglo JSON de personas de contacto
--     [{"name": "...", "phone": "...", "email": "...", "position": "..."}]
CREATE TABLE admin.clients (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name           text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 200),
    identification text NOT NULL CHECK (length(btrim(identification)) BETWEEN 1 AND 40), -- RIF / NIT / RUC…
    address        text CHECK (address IS NULL OR length(address) <= 400),
    phone          text CHECK (phone IS NULL OR length(phone) <= 40),
    email          text CHECK (email IS NULL OR length(email) <= 254),
    contacts       jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(contacts) = 'array'),
    active         boolean NOT NULL DEFAULT true,
    created_by     uuid REFERENCES admin.users(id) ON DELETE SET NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);
-- La identificación no se repite (sin distinguir mayúsculas ni espacios).
CREATE UNIQUE INDEX clients_identification_uq ON admin.clients (lower(btrim(identification)));
CREATE INDEX clients_name_idx ON admin.clients (lower(name));
