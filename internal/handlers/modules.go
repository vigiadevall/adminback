package handlers

import (
	"math"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/vigiadevall/adminback/internal/httpx"
)

// ---------- Catálogo de módulos (admin.modules) ----------
// Código = el de profile.modules en la base de cada cliente (p.ej. "hse").
// Costos por plazo: 3 meses, 6 meses y 1 año. Lectura: cualquier usuario con sesión; escritura: Admin.

var (
	moduleCodeRe = regexp.MustCompile(`^[a-z][a-z0-9_]{1,30}$`)
	currencyRe   = regexp.MustCompile(`^[A-Z]{3}$`)
)

const moduleSelect = `SELECT m.id::text AS id, m.code, m.name, m.description, m.currency,
	m.price_3m::float8 AS price_3m, m.price_6m::float8 AS price_6m, m.price_12m::float8 AS price_12m,
	m.active, m.created_at, m.updated_at,
	(SELECT count(*) FROM admin.client_modules cm
	  WHERE cm.module_id = m.id AND cm.revoked_at IS NULL AND cm.expires_at > now()) AS active_clients
	FROM admin.modules m`

type moduleInput struct {
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Currency    string   `json:"currency"`
	Price3m     *float64 `json:"price_3m"`
	Price6m     *float64 `json:"price_6m"`
	Price12m    *float64 `json:"price_12m"`
	Active      *bool    `json:"active"`
}

func validPrice(p *float64) bool {
	return p == nil || (*p >= 0 && *p < 1e10 && !math.IsNaN(*p) && math.Round(*p*100) == *p*100)
}

func (in *moduleInput) normalize() string {
	in.Code = strings.ToLower(strings.TrimSpace(in.Code))
	in.Name = strings.Join(strings.Fields(in.Name), " ")
	in.Description = strings.TrimSpace(in.Description)
	in.Currency = strings.ToUpper(strings.TrimSpace(in.Currency))
	if in.Currency == "" {
		in.Currency = "USD"
	}
	switch {
	case !moduleCodeRe.MatchString(in.Code):
		return "El código va en minúsculas, sin espacios (p.ej. hse); debe ser el mismo del módulo en la plataforma"
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 120:
		return "Escribe el nombre del módulo (hasta 120 caracteres)"
	case utf8.RuneCountInString(in.Description) > 500:
		return "La descripción admite hasta 500 caracteres"
	case !currencyRe.MatchString(in.Currency):
		return "La moneda es un código de 3 letras (USD, VES, COP…)"
	case !validPrice(in.Price3m) || !validPrice(in.Price6m) || !validPrice(in.Price12m):
		return "Los costos deben ser números positivos con hasta 2 decimales"
	}
	return ""
}

// GET /api/modules?active=
func (a *App) listModules(w http.ResponseWriter, r *http.Request) {
	where := "TRUE"
	switch r.URL.Query().Get("active") {
	case "true":
		where = "m.active"
	case "false":
		where = "NOT m.active"
	}
	rows, err := a.DB.Query(r.Context(), moduleSelect+" WHERE "+where+" ORDER BY lower(m.name)")
	if err != nil {
		httpx.DBError(w, err)
		return
	}
	items, err := pgx.CollectRows(rows, pgx.RowToMap)
	if err != nil {
		httpx.DBError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items)})
}

func (a *App) respondModule(w http.ResponseWriter, r *http.Request, id string, status int) {
	rows, err := a.DB.Query(r.Context(), moduleSelect+" WHERE m.id = $1", id)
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

// POST /api/modules  y  PUT /api/modules/{id}
func (a *App) saveModule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id != "" && !httpx.IsUUID(id) {
		httpx.Error(w, http.StatusBadRequest, "Identificador inválido")
		return
	}
	var in moduleInput
	if !httpx.Decode(w, r, &in) {
		return
	}
	if msg := in.normalize(); msg != "" {
		httpx.Error(w, http.StatusBadRequest, msg)
		return
	}
	active := in.Active == nil || *in.Active
	ctx := r.Context()
	var err error
	status := http.StatusOK
	if id == "" {
		status = http.StatusCreated
		err = a.DB.QueryRow(ctx, `INSERT INTO admin.modules (code, name, description, currency, price_3m, price_6m, price_12m, active)
			VALUES ($1, $2, NULLIF($3, ''), $4, $5, $6, $7, $8) RETURNING id::text`,
			in.Code, in.Name, in.Description, in.Currency, in.Price3m, in.Price6m, in.Price12m, active).Scan(&id)
	} else {
		tag, uerr := a.DB.Exec(ctx, `UPDATE admin.modules SET code = $2, name = $3, description = NULLIF($4, ''),
			currency = $5, price_3m = $6, price_6m = $7, price_12m = $8, active = $9, updated_at = now() WHERE id = $1`,
			id, in.Code, in.Name, in.Description, in.Currency, in.Price3m, in.Price6m, in.Price12m, active)
		err = uerr
		if err == nil && tag.RowsAffected() == 0 {
			httpx.Error(w, http.StatusNotFound, "No encontramos el módulo")
			return
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "modules_code_uq") {
			httpx.Error(w, http.StatusConflict, "Ya existe un módulo con ese código")
			return
		}
		httpx.DBError(w, err)
		return
	}
	a.respondModule(w, r, id, status)
}
