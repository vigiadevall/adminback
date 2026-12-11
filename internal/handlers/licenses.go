package handlers

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/vigiadevall/adminback/internal/httpx"
)

// ---------- Asignación de módulos a clientes (licencias) ----------
//
// Cada cliente tiene su propia instalación (Vercel, base de datos y archivos). Al asignarle un
// módulo por un plazo (3, 6 o 12 meses) se genera un token de licencia que se guarda:
//   - aquí, en admin.client_modules (perfil del cliente), y
//   - en la base del cliente: profile.modules.token_admin y expires_at del módulo.
// La plataforma del cliente solo activa el módulo si su administrador ingresa ese token
// (token = token_admin) y expires_at no pasó. Las credenciales de la base del cliente se piden
// en cada asignación o revocación y NO se guardan (solo el servidor, como referencia).

var termMonths = map[string]int{"3m": 3, "6m": 6, "12m": 12}

const (
	expiringSoon  = 15 * 24 * time.Hour
	remoteTimeout = 15 * time.Second
)

func newLicenseToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "vga_" + base64.RawURLEncoding.EncodeToString(b), nil
}

// remoteError: mensaje para el usuario sin datos de la conexión (usuario, contraseña).
type remoteError string

func (e remoteError) Error() string { return string(e) }

// withClientDB abre una conexión corta a la base del cliente y verifica que tenga la
// estructura de Vigía (profile.modules). Devuelve el servidor (sin credenciales).
func withClientDB(ctx context.Context, dbURL string, fn func(ctx context.Context, conn *pgx.Conn) error) (string, error) {
	dbURL = strings.TrimSpace(dbURL)
	if !strings.HasPrefix(dbURL, "postgres://") && !strings.HasPrefix(dbURL, "postgresql://") {
		return "", remoteError("La URL de la base del cliente debe empezar con postgres:// o postgresql://")
	}
	cfg, err := pgx.ParseConfig(dbURL)
	if err != nil {
		return "", remoteError("La URL de la base del cliente no es válida")
	}
	cfg.ConnectTimeout = 10 * time.Second
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol // funciona también con poolers
	cctx, cancel := context.WithTimeout(ctx, remoteTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(cctx, cfg)
	if err != nil {
		return cfg.Host, remoteError("No se pudo conectar a la base del cliente (" + cfg.Host +
			"). Revisa la URL, el usuario, la contraseña y que el servidor acepte conexiones.")
	}
	defer conn.Close(context.Background())
	var ok bool
	if err := conn.QueryRow(cctx, `SELECT to_regclass('profile.modules') IS NOT NULL`).Scan(&ok); err != nil || !ok {
		return cfg.Host, remoteError("La base del cliente no tiene la estructura de Vigía (falta profile.modules). " +
			"Despliega y migra su backprofile antes de asignar módulos.")
	}
	return cfg.Host, fn(cctx, conn)
}

const clientModuleSelect = `SELECT cm.id::text AS id, cm.client_id::text AS client_id, cm.module_id::text AS module_id,
	m.code AS module_code, m.name AS module_name, cm.term, cm.price::float8 AS price, cm.currency,
	cm.starts_at, cm.expires_at, cm.token_admin, cm.db_host, cm.notes, cm.revoked_at, cm.created_at,
	u.full_name AS created_by_name,
	CASE WHEN cm.revoked_at IS NOT NULL THEN 'revocado'
	     WHEN cm.expires_at <= now() THEN 'vencido'
	     WHEN cm.starts_at > now() THEN 'programado'
	     WHEN cm.expires_at <= now() + interval '15 days' THEN 'por_vencer'
	     ELSE 'vigente' END AS status
	FROM admin.client_modules cm
	JOIN admin.modules m ON m.id = cm.module_id
	LEFT JOIN admin.users u ON u.id = cm.created_by`

// GET /api/clients/{id}/modules — módulos asignados (historial). El token solo lo ve Admin.
func (a *App) listClientModules(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.PathID(w, r)
	if !ok {
		return
	}
	rows, err := a.DB.Query(r.Context(), clientModuleSelect+" WHERE cm.client_id = $1 ORDER BY cm.created_at DESC", id)
	if err != nil {
		httpx.DBError(w, err)
		return
	}
	items, err := pgx.CollectRows(rows, pgx.RowToMap)
	if err != nil {
		httpx.DBError(w, err)
		return
	}
	if me := userFrom(r.Context()); me == nil || me.UserType != "admin" {
		for _, it := range items {
			if t, ok := it["token_admin"].(string); ok && len(t) > 8 {
				it["token_admin"] = t[:8] + "…"
			}
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items)})
}

type assignInput struct {
	ModuleID    string   `json:"module_id"`
	Term        string   `json:"term"`
	Price       *float64 `json:"price"`        // vacío = el del catálogo para el plazo
	StartsOn    string   `json:"starts_on"`    // AAAA-MM-DD; vacío = ahora
	DatabaseURL string   `json:"database_url"` // vacío = la guardada (cifrada) del cliente
	// Guardar (cifrada) la URL indicada para próximas asignaciones.
	SaveDatabase bool   `json:"save_database"`
	Notes        string `json:"notes"`
}

// POST /api/clients/{id}/modules — asigna un módulo (solo Admin).
func (a *App) assignModule(w http.ResponseWriter, r *http.Request) {
	clientID, ok := httpx.PathID(w, r)
	if !ok {
		return
	}
	var in assignInput
	if !httpx.Decode(w, r, &in) {
		return
	}
	in.Notes = strings.TrimSpace(in.Notes)
	months, okTerm := termMonths[in.Term]
	switch {
	case !httpx.IsUUID(in.ModuleID):
		httpx.Error(w, http.StatusBadRequest, "Selecciona el módulo")
		return
	case !okTerm:
		httpx.Error(w, http.StatusBadRequest, "Selecciona el plazo (3 meses, 6 meses o 1 año)")
		return
	case !validPrice(in.Price):
		httpx.Error(w, http.StatusBadRequest, "El precio debe ser un número positivo con hasta 2 decimales")
		return
	case utf8.RuneCountInString(in.Notes) > 1000:
		httpx.Error(w, http.StatusBadRequest, "Las notas admiten hasta 1000 caracteres")
		return
	}
	starts := time.Now().UTC()
	if in.StartsOn != "" {
		d, err := time.Parse("2006-01-02", in.StartsOn)
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, "Fecha de inicio inválida (AAAA-MM-DD)")
			return
		}
		starts = d.UTC()
	}
	expires := starts.AddDate(0, months, 0)
	if !expires.After(time.Now()) {
		httpx.Error(w, http.StatusBadRequest, "Con esa fecha de inicio la licencia ya estaría vencida")
		return
	}

	ctx := r.Context()
	var clientActive, moduleActive bool
	var code, name, currency string
	var catalog *float64
	if err := a.DB.QueryRow(ctx, `SELECT c.active, m.active, m.code, m.name, m.currency,
			CASE $3 WHEN '3m' THEN m.price_3m WHEN '6m' THEN m.price_6m ELSE m.price_12m END::float8
		FROM admin.clients c, admin.modules m WHERE c.id = $1 AND m.id = $2`, clientID, in.ModuleID, in.Term).
		Scan(&clientActive, &moduleActive, &code, &name, &currency, &catalog); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.Error(w, http.StatusNotFound, "No encontramos el cliente o el módulo")
			return
		}
		httpx.DBError(w, err)
		return
	}
	switch {
	case !clientActive:
		httpx.Error(w, http.StatusBadRequest, "El cliente está inactivo")
		return
	case !moduleActive:
		httpx.Error(w, http.StatusBadRequest, "El módulo está inactivo en el catálogo")
		return
	}
	price := in.Price
	if price == nil {
		price = catalog
	}
	if price == nil {
		httpx.Error(w, http.StatusBadRequest, "El módulo no tiene costo para ese plazo: indica el precio acordado")
		return
	}
	dbURL, err := a.clientDatabaseURL(ctx, clientID, in.DatabaseURL)
	if err != nil {
		respondRemote(w, err)
		return
	}
	token, err := newLicenseToken()
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "No se pudo generar el token")
		return
	}

	// Primero se registra aquí (sin confirmar), luego se escribe en la base del cliente y,
	// si todo salió bien, se confirma. Si la base del cliente falla, no queda nada registrado.
	tx, err := a.DB.Begin(ctx)
	if err != nil {
		httpx.DBError(w, err)
		return
	}
	defer tx.Rollback(ctx)
	// Una asignación nueva reemplaza a la vigente del mismo módulo (renovación o cambio de plazo).
	if _, err := tx.Exec(ctx, `UPDATE admin.client_modules SET revoked_at = now()
		WHERE client_id = $1 AND module_id = $2 AND revoked_at IS NULL AND expires_at > now()`, clientID, in.ModuleID); err != nil {
		httpx.DBError(w, err)
		return
	}
	var id string
	if err := tx.QueryRow(ctx, `INSERT INTO admin.client_modules (client_id, module_id, term, price, currency, starts_at,
			expires_at, token_admin, notes, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULLIF($9, ''), $10) RETURNING id::text`,
		clientID, in.ModuleID, in.Term, *price, currency, starts, expires, token, in.Notes, userFrom(ctx).ID).Scan(&id); err != nil {
		httpx.DBError(w, err)
		return
	}
	host, err := withClientDB(ctx, dbURL, func(ctx context.Context, conn *pgx.Conn) error {
		// Si el administrador del cliente ya tenía otro token, el módulo queda inactivo hasta
		// que ingrese el nuevo (misma regla de la licencia en backprofile).
		_, err := conn.Exec(ctx, `INSERT INTO profile.modules (code, name, active, token_admin, expires_at)
			VALUES ($1, $2, false, $3, $4)
			ON CONFLICT (code) DO UPDATE SET token_admin = EXCLUDED.token_admin, expires_at = EXCLUDED.expires_at,
				active = profile.modules.active AND profile.modules.token IS NOT NULL
					AND profile.modules.token = EXCLUDED.token_admin AND EXCLUDED.expires_at > now(),
				updated_at = now()`, code, name, token, expires)
		if err != nil {
			return remoteError("La base del cliente rechazó la actualización del módulo")
		}
		return nil
	})
	if err != nil {
		respondRemote(w, err)
		return
	}
	if _, err := tx.Exec(ctx, `UPDATE admin.client_modules SET db_host = $2 WHERE id = $1`, id, host); err != nil {
		httpx.DBError(w, err)
		return
	}
	// La URL escrita (y que funcionó) queda guardada cifrada en el cliente, si se pidió.
	if in.SaveDatabase && strings.TrimSpace(in.DatabaseURL) != "" {
		enc, err := a.sealDatabase(clientID, in.DatabaseURL)
		if err != nil {
			respondRemote(w, err)
			return
		}
		if _, err := tx.Exec(ctx, `UPDATE admin.clients SET db_url_enc = $2, db_host = $3, db_url_updated_at = now()
			WHERE id = $1`, clientID, enc, host); err != nil {
			httpx.DBError(w, err)
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		httpx.DBError(w, err)
		return
	}
	a.respondClientModule(w, r, id, http.StatusCreated)
}

func (a *App) respondClientModule(w http.ResponseWriter, r *http.Request, id string, status int) {
	rows, err := a.DB.Query(r.Context(), clientModuleSelect+" WHERE cm.id = $1", id)
	if err != nil {
		httpx.DBError(w, err)
		return
	}
	item, err := pgx.CollectExactlyOneRow(rows, pgx.RowToMap)
	if err != nil {
		httpx.DBError(w, err)
		return
	}
	httpx.JSON(w, status, item)
}

// POST /api/client-modules/{id}/revoke {database_url} — retira la licencia (solo Admin).
func (a *App) revokeModule(w http.ResponseWriter, r *http.Request) {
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
	ctx := r.Context()
	var code, token, clientID string
	var revoked *time.Time
	if err := a.DB.QueryRow(ctx, `SELECT m.code, cm.token_admin, cm.revoked_at, cm.client_id::text FROM admin.client_modules cm
		JOIN admin.modules m ON m.id = cm.module_id WHERE cm.id = $1`, id).Scan(&code, &token, &revoked, &clientID); err != nil {
		httpx.DBError(w, err)
		return
	}
	if revoked != nil {
		httpx.Error(w, http.StatusConflict, "La asignación ya estaba revocada")
		return
	}
	dbURL, err := a.clientDatabaseURL(ctx, clientID, in.DatabaseURL)
	if err != nil {
		respondRemote(w, err)
		return
	}
	_, err = withClientDB(ctx, dbURL, func(ctx context.Context, conn *pgx.Conn) error {
		// Solo si la base sigue con este token (no se pisa una asignación más nueva).
		_, err := conn.Exec(ctx, `UPDATE profile.modules SET token_admin = NULL, expires_at = now(), active = false,
			updated_at = now() WHERE code = $1 AND token_admin = $2`, code, token)
		if err != nil {
			return remoteError("La base del cliente rechazó la actualización del módulo")
		}
		return nil
	})
	if err != nil {
		respondRemote(w, err)
		return
	}
	if _, err := a.DB.Exec(ctx, `UPDATE admin.client_modules SET revoked_at = now() WHERE id = $1`, id); err != nil {
		httpx.DBError(w, err)
		return
	}
	a.respondClientModule(w, r, id, http.StatusOK)
}

// POST /api/licenses/verify {token} — valida un token y su vencimiento (público, con límite por IP).
// Lo puede usar la plataforma de un cliente para confirmar su licencia con Vigía.
func (a *App) verifyLicense(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if !httpx.Decode(w, r, &in) {
		return
	}
	in.Token = strings.TrimSpace(in.Token)
	if in.Token == "" || len(in.Token) > 200 {
		httpx.Error(w, http.StatusBadRequest, "Indica el token")
		return
	}
	var code, client, status string
	var expires time.Time
	err := a.DB.QueryRow(r.Context(), `SELECT m.code, c.name, cm.expires_at,
			CASE WHEN cm.revoked_at IS NOT NULL THEN 'revocado' WHEN cm.expires_at <= now() THEN 'vencido'
			     WHEN cm.starts_at > now() THEN 'programado' ELSE 'vigente' END
		FROM admin.client_modules cm JOIN admin.modules m ON m.id = cm.module_id JOIN admin.clients c ON c.id = cm.client_id
		WHERE cm.token_admin = $1`, in.Token).Scan(&code, &client, &expires, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.JSON(w, http.StatusOK, map[string]any{"valid": false, "status": "desconocido"})
		return
	}
	if err != nil {
		httpx.DBError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"valid": status == "vigente", "status": status, "module_code": code,
		"client": client, "expires_at": expires})
}
