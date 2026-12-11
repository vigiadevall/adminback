-- Esquema base del panel de administración (adminback). Todas sus tablas viven en el
-- esquema "admin", independiente de "profile" (backprofile) y "hse" (backhse).
-- Agrega aquí nuevas migraciones como 002_*.sql, 003_*.sql… (se aplican en orden, una sola vez).

CREATE SCHEMA IF NOT EXISTS admin;

-- Parámetros generales del panel (clave → valor).
CREATE TABLE admin.settings (
    key        text PRIMARY KEY,
    value      text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
