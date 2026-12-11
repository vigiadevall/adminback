package handlers

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/vigiadevall/adminback/internal/httpx"
)

// ---------- Clientes (admin.clients) ----------
// Lectura: cualquier usuario con sesión. Crear y editar: Admin y Power.
// No se eliminan: se desactivan.

const maxContacts = 30

type clientContact struct {
	Name     string `json:"name"`
	Phone    string `json:"phone"`
	Email    string `json:"email"`
	Position string `json:"position"` // cargo
}

type clientInput struct {
	Name           string          `json:"name"`
	Identification string          `json:"identification"`
	Address        string          `json:"address"`
	Phone          string          `json:"phone"`
	Email          string          `json:"email"`
	Contacts       []clientContact `json:"contacts"`
	Active         *bool           `json:"active"`
}

func tooLong(s string, n int) bool { return utf8.RuneCountInString(s) > n }

func (in *clientInput) normalize() string {
	trim := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	in.Name, in.Identification = trim(in.Name), strings.ToUpper(trim(in.Identification))
	in.Address, in.Phone = trim(in.Address), trim(in.Phone)
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	switch {
	case in.Name == "" || tooLong(in.Name, 200):
		return "Escribe el nombre del cliente (hasta 200 caracteres)"
	case in.Identification == "" || tooLong(in.Identification, 40):
		return "Escribe la identificación (RIF, NIT…; hasta 40 caracteres)"
	case tooLong(in.Address, 400):
		return "La dirección admite hasta 400 caracteres"
	case tooLong(in.Phone, 40):
		return "El teléfono admite hasta 40 caracteres"
	case in.Email != "" && (len(in.Email) > 254 || !emailRe.MatchString(in.Email)):
		return "El correo del cliente no es válido"
	case len(in.Contacts) > maxContacts:
		return "Máximo 30 contactos por cliente"
	}
	clean := []clientContact{}
	for i, c := range in.Contacts {
		c.Name, c.Phone, c.Position = trim(c.Name), trim(c.Phone), trim(c.Position)
		c.Email = strings.ToLower(strings.TrimSpace(c.Email))
		if c.Name == "" && c.Phone == "" && c.Email == "" && c.Position == "" {
			continue // fila vacía
		}
		n := "Contacto " + strconv.Itoa(i+1) + ": "
		switch {
		case c.Name == "" || tooLong(c.Name, 160):
			return n + "escribe el nombre (hasta 160 caracteres)"
		case tooLong(c.Phone, 40) || tooLong(c.Position, 120):
			return n + "el teléfono admite 40 caracteres y el cargo 120"
		case c.Email != "" && (len(c.Email) > 254 || !emailRe.MatchString(c.Email)):
			return n + "el correo no es válido"
		}
		clean = append(clean, c)
	}
	in.Contacts = clean
	return ""
}

const clientSelect = `SELECT c.id::text AS id, c.name, c.identification, c.address, c.phone, c.email, c.contacts,
	jsonb_array_length(c.contacts) AS contacts_count, c.active, c.created_at, c.updated_at,
	c.db_host, (c.db_url_enc IS NOT NULL) AS has_database, c.db_url_updated_at,
	u.full_name AS created_by_name
	FROM admin.clients c LEFT JOIN admin.users u ON u.id = c.created_by`

// GET /api/clients?q=&active=&page=&page_size=
func (a *App) listClients(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	where, args := []string{"TRUE"}, []any{}
	if s := strings.TrimSpace(q.Get("q")); s != "" {
		args = append(args, "%"+s+"%")
		n := strconv.Itoa(len(args))
		where = append(where, "(c.name ILIKE $"+n+" OR c.identification ILIKE $"+n+" OR c.email ILIKE $"+n+
			" OR c.contacts::text ILIKE $"+n+")")
	}
	switch q.Get("active") {
	case "true":
		where = append(where, "c.active")
	case "false":
		where = append(where, "NOT c.active")
	}
	page, _ := strconv.Atoi(q.Get("page"))
	size, _ := strconv.Atoi(q.Get("page_size"))
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	cond := strings.Join(where, " AND ")
	ctx := r.Context()
	var total int64
	if err := a.DB.QueryRow(ctx, "SELECT count(*) FROM admin.clients c WHERE "+cond, args...).Scan(&total); err != nil {
		httpx.DBError(w, err)
		return
	}
	// Totales por estado (para los filtros).
	var actives, inactives int64
	if err := a.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE active), count(*) FILTER (WHERE NOT active)
		FROM admin.clients`).Scan(&actives, &inactives); err != nil {
		httpx.DBError(w, err)
		return
	}
	args = append(args, size, (page-1)*size)
	rows, err := a.DB.Query(ctx, clientSelect+" WHERE "+cond+" ORDER BY lower(c.name) LIMIT $"+
		strconv.Itoa(len(args)-1)+" OFFSET $"+strconv.Itoa(len(args)), args...)
	if err != nil {
		httpx.DBError(w, err)
		return
	}
	items, err := pgx.CollectRows(rows, pgx.RowToMap)
	if err != nil {
		httpx.DBError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "page": page, "page_size": size,
		"counts": map[string]int64{"active": actives, "inactive": inactives}})
}

func (a *App) respondClient(w http.ResponseWriter, r *http.Request, id string, status int) {
	rows, err := a.DB.Query(r.Context(), clientSelect+" WHERE c.id = $1", id)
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

// GET /api/clients/{id}
func (a *App) getClient(w http.ResponseWriter, r *http.Request) {
	if id, ok := httpx.PathID(w, r); ok {
		a.respondClient(w, r, id, http.StatusOK)
	}
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// POST /api/clients  y  PUT /api/clients/{id}
func (a *App) saveClient(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id != "" && !httpx.IsUUID(id) {
		httpx.Error(w, http.StatusBadRequest, "Identificador inválido")
		return
	}
	var in clientInput
	if !httpx.Decode(w, r, &in) {
		return
	}
	if msg := in.normalize(); msg != "" {
		httpx.Error(w, http.StatusBadRequest, msg)
		return
	}
	contacts, _ := json.Marshal(in.Contacts)
	active := in.Active == nil || *in.Active
	ctx := r.Context()
	var err error
	status := http.StatusOK
	if id == "" {
		status = http.StatusCreated
		me := userFrom(ctx)
		err = a.DB.QueryRow(ctx, `INSERT INTO admin.clients (name, identification, address, phone, email, contacts, active, created_by)
			VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8) RETURNING id::text`,
			in.Name, in.Identification, nullable(in.Address), nullable(in.Phone), nullable(in.Email), string(contacts),
			active, me.ID).Scan(&id)
	} else {
		tag, uerr := a.DB.Exec(ctx, `UPDATE admin.clients SET name = $2, identification = $3, address = $4, phone = $5,
			email = $6, contacts = $7::jsonb, active = $8, updated_at = now() WHERE id = $1`,
			id, in.Name, in.Identification, nullable(in.Address), nullable(in.Phone), nullable(in.Email), string(contacts), active)
		err = uerr
		if err == nil && tag.RowsAffected() == 0 {
			httpx.Error(w, http.StatusNotFound, "No encontramos el cliente")
			return
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "clients_identification_uq") {
			httpx.Error(w, http.StatusConflict, "Ya existe un cliente con esa identificación")
			return
		}
		httpx.DBError(w, err)
		return
	}
	a.respondClient(w, r, id, status)
}
