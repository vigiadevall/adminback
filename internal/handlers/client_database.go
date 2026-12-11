package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/vigiadevall/adminback/internal/httpx"
	"github.com/vigiadevall/adminback/internal/secret"
)

// ---------- Credenciales de la base de datos del cliente (cifradas) ----------
//
// Se guardan cifradas (AES-256-GCM, CREDENTIALS_KEY) en admin.clients.db_url_enc, amarradas
// al id del cliente. Nunca salen por la API: solo el servidor (db_host). Se usan al asignar o
// revocar módulos cuando no se escribe otra URL.

var errNoDatabase = remoteError("El cliente no tiene credenciales de base de datos guardadas: ingresa la URL")

func (a *App) sealDatabase(clientID, dbURL string) ([]byte, error) {
	if a.Secrets == nil {
		return nil, remoteError("No se pueden guardar credenciales: falta CREDENTIALS_KEY en adminback")
	}
	return a.Secrets.Seal([]byte(strings.TrimSpace(dbURL)), []byte(clientID))
}

// clientDatabaseURL: la URL indicada o, si viene vacía, la guardada (descifrada).
func (a *App) clientDatabaseURL(ctx context.Context, clientID, provided string) (string, error) {
	if strings.TrimSpace(provided) != "" {
		return provided, nil
	}
	var enc []byte
	if err := a.DB.QueryRow(ctx, `SELECT db_url_enc FROM admin.clients WHERE id = $1`, clientID).Scan(&enc); err != nil {
		return "", err
	}
	if enc == nil {
		return "", errNoDatabase
	}
	plain, err := a.Secrets.Open(enc, []byte(clientID))
	if errors.Is(err, secret.ErrNoKey) {
		return "", remoteError("No se pueden leer las credenciales guardadas: falta CREDENTIALS_KEY en adminback")
	}
	if err != nil {
		return "", remoteError("No se pudieron descifrar las credenciales guardadas (¿cambió CREDENTIALS_KEY?). Ingrésalas de nuevo.")
	}
	return string(plain), nil
}

// PUT /api/clients/{id}/database {database_url}: prueba la conexión y guarda la URL cifrada.
func (a *App) saveClientDatabase(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.PathID(w, r)
	if !ok {
		return
	}
	var in struct {
		DatabaseURL string `json:"database_url"`
	}
	if !httpx.Decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.DatabaseURL) == "" {
		httpx.Error(w, http.StatusBadRequest, "Ingresa la URL de la base de datos del cliente")
		return
	}
	ctx := r.Context()
	host, err := withClientDB(ctx, in.DatabaseURL, func(context.Context, *pgx.Conn) error { return nil })
	if err != nil {
		respondRemote(w, err)
		return
	}
	enc, err := a.sealDatabase(id, in.DatabaseURL)
	if err != nil {
		respondRemote(w, err)
		return
	}
	tag, err := a.DB.Exec(ctx, `UPDATE admin.clients SET db_url_enc = $2, db_host = $3, db_url_updated_at = now()
		WHERE id = $1`, id, enc, host)
	if err != nil {
		httpx.DBError(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.Error(w, http.StatusNotFound, "No encontramos el cliente")
		return
	}
	a.respondClient(w, r, id, http.StatusOK)
}

// DELETE /api/clients/{id}/database: borra las credenciales guardadas.
func (a *App) deleteClientDatabase(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.PathID(w, r)
	if !ok {
		return
	}
	if _, err := a.DB.Exec(r.Context(), `UPDATE admin.clients SET db_url_enc = NULL, db_url_updated_at = now()
		WHERE id = $1`, id); err != nil {
		httpx.DBError(w, err)
		return
	}
	a.respondClient(w, r, id, http.StatusOK)
}

func respondRemote(w http.ResponseWriter, err error) {
	var re remoteError
	if errors.As(err, &re) {
		status := http.StatusBadGateway
		if err == errNoDatabase {
			status = http.StatusBadRequest
		}
		httpx.Error(w, status, string(re))
		return
	}
	httpx.Error(w, http.StatusBadGateway, "No se pudo conectar con la base del cliente")
}
