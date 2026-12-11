-- Credenciales de la base de datos de cada cliente, cifradas (AES-256-GCM con CREDENTIALS_KEY).
-- Nunca salen por la API: solo el servidor (db_host) como referencia.
ALTER TABLE admin.clients
    ADD COLUMN db_url_enc        bytea,
    ADD COLUMN db_host           text,
    ADD COLUMN db_url_updated_at timestamptz;
