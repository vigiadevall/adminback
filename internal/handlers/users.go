package handlers

import (
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/vigiadevall/adminback/internal/httpx"
)

// ---------- Usuarios del panel (admin.users) ----------
// Solo el tipo "admin" los gestiona. Tipos: admin | power | basic.

var (
	userTypes = []string{"admin", "power", "basic"}
	aliasRe   = regexp.MustCompile(`^[a-zA-Z0-9._-]{3,40}$`)
	emailRe   = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
	photoRe   = regexp.MustCompile(`^data:image/(png|jpeg|webp);base64,[A-Za-z0-9+/=]+$`)
)

const maxPhotoChars = 700_000 // ~500 KB de imagen

const userSelect = `SELECT id::text AS id, full_name, alias, email, user_type, photo, active, created_at, updated_at,
	last_login_at FROM admin.users`

type userInput struct {
	FullName string  `json:"full_name"`
	Alias    string  `json:"alias"`
	Email    string  `json:"email"`
	UserType string  `json:"user_type"`
	Photo    *string `json:"photo"` // data URI; "" = quitar; omitido = sin cambios
	Active   *bool   `json:"active"`
}

func (in *userInput) normalize() string {
	in.FullName = strings.Join(strings.Fields(in.FullName), " ")
	in.Alias = strings.TrimSpace(in.Alias)
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	switch {
	case in.FullName == "" || utf8.RuneCountInString(in.FullName) > 160:
		return "Escribe el nombre completo (hasta 160 caracteres)"
	case !aliasRe.MatchString(in.Alias):
		return "El alias admite de 3 a 40 letras, números, punto, guion o guion bajo (sin espacios)"
	case len(in.Email) > 254 || !emailRe.MatchString(in.Email):
		return "El correo no es válido"
	case !slices.Contains(userTypes, in.UserType):
		return "Tipo de usuario inválido (admin, power o basic)"
	case in.Photo != nil && *in.Photo != "" && (len(*in.Photo) > maxPhotoChars || !photoRe.MatchString(*in.Photo)):
		return "La imagen debe ser PNG, JPEG o WebP de hasta 500 KB"
	}
	return ""
}

// GET /api/users?q=&type=&active=
func (a *App) listUsers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	where, args := []string{"TRUE"}, []any{}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	if s := strings.TrimSpace(q.Get("q")); s != "" {
		add("(full_name ILIKE ? OR alias ILIKE ? OR email ILIKE ?)", "%"+s+"%")
	}
	if t := q.Get("type"); t != "" {
		if !slices.Contains(userTypes, t) {
			httpx.Error(w, http.StatusBadRequest, "Filtro type inválido")
			return
		}
		add("user_type = ?", t)
	}
	switch q.Get("active") {
	case "true":
		where = append(where, "active")
	case "false":
		where = append(where, "NOT active")
	}
	rows, err := a.DB.Query(r.Context(), userSelect+" WHERE "+strings.Join(where, " AND ")+" ORDER BY lower(full_name)", args...)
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

func (a *App) respondUser(w http.ResponseWriter, r *http.Request, id string, status int) {
	rows, err := a.DB.Query(r.Context(), userSelect+" WHERE id = $1", id)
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

// POST /api/users
func (a *App) createUser(w http.ResponseWriter, r *http.Request) {
	var in userInput
	if !httpx.Decode(w, r, &in) {
		return
	}
	if msg := in.normalize(); msg != "" {
		httpx.Error(w, http.StatusBadRequest, msg)
		return
	}
	active := in.Active == nil || *in.Active
	var photo *string
	if in.Photo != nil && *in.Photo != "" {
		photo = in.Photo
	}
	var id string
	err := a.DB.QueryRow(r.Context(), `INSERT INTO admin.users (full_name, alias, email, user_type, photo, active)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id::text`,
		in.FullName, in.Alias, in.Email, in.UserType, photo, active).Scan(&id)
	if err != nil {
		a.userDBError(w, err)
		return
	}
	a.respondUser(w, r, id, http.StatusCreated)
}

// PUT /api/users/{id}
func (a *App) updateUser(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.PathID(w, r)
	if !ok {
		return
	}
	var in userInput
	if !httpx.Decode(w, r, &in) {
		return
	}
	if msg := in.normalize(); msg != "" {
		httpx.Error(w, http.StatusBadRequest, msg)
		return
	}
	me := userFrom(r.Context())
	active := in.Active == nil || *in.Active
	if me != nil && me.ID == id && (!active || in.UserType != "admin") {
		httpx.Error(w, http.StatusBadRequest, "No puedes desactivarte ni quitarte el tipo Admin a ti mismo")
		return
	}
	tag, err := a.DB.Exec(r.Context(), `UPDATE admin.users SET full_name = $2, alias = $3, email = $4, user_type = $5,
		active = $6, photo = CASE WHEN $7::boolean THEN NULLIF($8, '') ELSE photo END, updated_at = now()
		WHERE id = $1`, id, in.FullName, in.Alias, in.Email, in.UserType, active, in.Photo != nil, deref(in.Photo))
	if err != nil {
		a.userDBError(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.Error(w, http.StatusNotFound, "No encontramos el usuario")
		return
	}
	if !active { // al desactivar, se cierran sus sesiones
		_, _ = a.DB.Exec(r.Context(), `UPDATE admin.sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, id)
	}
	a.respondUser(w, r, id, http.StatusOK)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (a *App) userDBError(w http.ResponseWriter, err error) {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "users_alias_uq"):
		httpx.Error(w, http.StatusConflict, "Ya existe un usuario con ese alias")
	case strings.Contains(msg, "users_email_uq"):
		httpx.Error(w, http.StatusConflict, "Ya existe un usuario con ese correo")
	default:
		httpx.DBError(w, err)
	}
}
