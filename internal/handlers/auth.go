package handlers

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vigiadevall/adminback/internal/httpx"
	"github.com/vigiadevall/adminback/internal/mail"
)

// ---------- Acceso con código por correo ----------
//
// 1. POST /api/auth/request-code {login}: si el alias o correo es de un usuario activo, se le
//    envía un código de 6 dígitos que vence en 15 minutos. La respuesta es la misma exista o
//    no el usuario (no revela quién está registrado).
// 2. POST /api/auth/verify {login, code}: si el código es válido y no venció, se abre una
//    sesión de 5 días en una cookie httpOnly (solo se guarda el hash del token).
// Límites: 1 código por minuto y 6 por hora por usuario; 5 intentos por código.

const (
	codeTTL         = 15 * time.Minute
	sessionTTL      = 5 * 24 * time.Hour
	sessionCookie   = "vigia_admin_session"
	maxCodeAttempts = 5
	codeCooldown    = time.Minute
	maxCodesPerHour = 6
)

// SessionUser: usuario autenticado de la petición.
type SessionUser struct {
	ID       string `json:"id"`
	FullName string `json:"full_name"`
	Alias    string `json:"alias"`
	Email    string `json:"email"`
	UserType string `json:"user_type"`
	Photo    string `json:"photo,omitempty"`
}

type ctxUser struct{}

func userFrom(ctx context.Context) *SessionUser {
	u, _ := ctx.Value(ctxUser{}).(*SessionUser)
	return u
}

func (a *App) codeHash(userID, code string) string {
	m := hmac.New(sha256.New, a.Cfg.JWTSecret)
	m.Write([]byte(userID + ":" + code))
	return hex.EncodeToString(m.Sum(nil))
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// findActiveUser busca por alias o correo (sin distinguir mayúsculas) un usuario activo.
func (a *App) findActiveUser(ctx context.Context, login string) (*SessionUser, error) {
	u := &SessionUser{}
	err := a.DB.QueryRow(ctx, `SELECT id::text, full_name, alias, email, user_type FROM admin.users
		WHERE active AND (lower(alias) = lower($1) OR lower(email) = lower($1))`, strings.TrimSpace(login)).
		Scan(&u.ID, &u.FullName, &u.Alias, &u.Email, &u.UserType)
	if err != nil {
		return nil, err
	}
	return u, nil
}

const codeSentMessage = "Si el alias o correo corresponde a un usuario activo, le enviamos un código de 6 dígitos. Vence en 15 minutos."

// POST /api/auth/request-code {login}
func (a *App) requestCode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Login string `json:"login"`
	}
	if !httpx.Decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Login) == "" {
		httpx.Error(w, http.StatusBadRequest, "Escribe tu alias o correo")
		return
	}
	if !a.Mail.Enabled() && !a.Cfg.DevLogCodes {
		httpx.Error(w, http.StatusServiceUnavailable, "El envío de correos no está configurado (SEND_EMAIL / PASSEMAIL)")
		return
	}
	ctx := r.Context()
	ok := map[string]any{"sent": true, "message": codeSentMessage}
	u, err := a.findActiveUser(ctx, in.Login)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.JSON(w, http.StatusOK, ok) // misma respuesta: no revela si existe
		return
	}
	if err != nil {
		httpx.DBError(w, err)
		return
	}
	// Límites por usuario.
	var lastAt *time.Time
	var lastHour int
	if err := a.DB.QueryRow(ctx, `SELECT max(created_at), count(*) FILTER (WHERE created_at > now() - interval '1 hour')
		FROM admin.login_codes WHERE user_id = $1`, u.ID).Scan(&lastAt, &lastHour); err != nil {
		httpx.DBError(w, err)
		return
	}
	if lastAt != nil && time.Since(*lastAt) < codeCooldown {
		httpx.Error(w, http.StatusTooManyRequests, "Espera un minuto antes de pedir otro código")
		return
	}
	if lastHour >= maxCodesPerHour {
		httpx.Error(w, http.StatusTooManyRequests, "Pediste demasiados códigos. Intenta de nuevo en una hora.")
		return
	}
	code, err := randomCode()
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "No se pudo generar el código")
		return
	}
	// Un solo código vigente: los anteriores quedan anulados.
	if _, err := a.DB.Exec(ctx, `UPDATE admin.login_codes SET used_at = now() WHERE user_id = $1 AND used_at IS NULL`, u.ID); err != nil {
		httpx.DBError(w, err)
		return
	}
	if _, err := a.DB.Exec(ctx, `INSERT INTO admin.login_codes (user_id, code_hash, expires_at) VALUES ($1, $2, $3)`,
		u.ID, a.codeHash(u.ID, code), time.Now().Add(codeTTL)); err != nil {
		httpx.DBError(w, err)
		return
	}
	if !a.Mail.Enabled() {
		slog.Warn("DEV_LOG_CODES: código de acceso (solo desarrollo)", "alias", u.Alias, "code", code)
		httpx.JSON(w, http.StatusOK, ok)
		return
	}
	msg, err := mail.LoginCode(u.Email, mail.LoginCodeData{Name: strings.Fields(u.FullName + " ")[0], Code: code,
		Minutes: int(codeTTL.Minutes())})
	if err == nil {
		sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err = a.Mail.Send(sctx, msg)
		cancel()
	}
	if err != nil {
		slog.Warn("no se pudo enviar el código de acceso", "user", u.ID, "err", err)
		httpx.Error(w, http.StatusBadGateway, "No pudimos enviar el correo. Intenta de nuevo en unos minutos.")
		return
	}
	httpx.JSON(w, http.StatusOK, ok)
}

// POST /api/auth/verify {login, code}
func (a *App) verifyCode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Login string `json:"login"`
		Code  string `json:"code"`
	}
	if !httpx.Decode(w, r, &in) {
		return
	}
	in.Code = strings.TrimSpace(in.Code)
	if len(in.Code) != 6 || strings.Trim(in.Code, "0123456789") != "" {
		httpx.Error(w, http.StatusBadRequest, "El código tiene 6 dígitos")
		return
	}
	const invalid = "El código no es válido o ya venció. Pide uno nuevo."
	ctx := r.Context()
	u, err := a.findActiveUser(ctx, in.Login)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, http.StatusBadRequest, invalid)
		return
	}
	if err != nil {
		httpx.DBError(w, err)
		return
	}
	tx, err := a.DB.Begin(ctx)
	if err != nil {
		httpx.DBError(w, err)
		return
	}
	defer tx.Rollback(ctx)
	var codeID, hash string
	var attempts int
	err = tx.QueryRow(ctx, `SELECT id::text, code_hash, attempts FROM admin.login_codes
		WHERE user_id = $1 AND used_at IS NULL AND expires_at > now()
		ORDER BY created_at DESC LIMIT 1 FOR UPDATE`, u.ID).Scan(&codeID, &hash, &attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, http.StatusBadRequest, invalid)
		return
	}
	if err != nil {
		httpx.DBError(w, err)
		return
	}
	if !hmac.Equal([]byte(hash), []byte(a.codeHash(u.ID, in.Code))) {
		// Intento fallido; al quinto, el código se anula.
		_, _ = tx.Exec(ctx, `UPDATE admin.login_codes SET attempts = attempts + 1,
			used_at = CASE WHEN attempts + 1 >= $2 THEN now() ELSE NULL END WHERE id = $1`, codeID, maxCodeAttempts)
		_ = tx.Commit(ctx)
		left := maxCodeAttempts - attempts - 1
		if left <= 0 {
			httpx.Error(w, http.StatusBadRequest, "Demasiados intentos. Pide un código nuevo.")
			return
		}
		httpx.Error(w, http.StatusBadRequest, fmt.Sprintf("Código incorrecto. Te quedan %d intentos.", left))
		return
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		httpx.Error(w, http.StatusInternalServerError, "No se pudo abrir la sesión")
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	expires := time.Now().Add(sessionTTL)
	ua := r.UserAgent()
	if len(ua) > 300 {
		ua = ua[:300]
	}
	if _, err := tx.Exec(ctx, `UPDATE admin.login_codes SET used_at = now() WHERE id = $1`, codeID); err == nil {
		_, err = tx.Exec(ctx, `INSERT INTO admin.sessions (user_id, token_hash, expires_at, user_agent) VALUES ($1, $2, $3, $4)`,
			u.ID, tokenHash(token), expires, ua)
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE admin.users SET last_login_at = now() WHERE id = $1`, u.ID)
		}
		if err == nil {
			err = tx.Commit(ctx)
		}
		if err != nil {
			httpx.DBError(w, err)
			return
		}
	} else {
		httpx.DBError(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", Expires: expires, MaxAge: int(sessionTTL.Seconds()),
		HttpOnly: true, Secure: a.Cfg.CookieSecure, SameSite: http.SameSiteLaxMode,
	})
	a.respondMe(w, r, u.ID, expires)
}

// sessionFor devuelve el usuario de la cookie (nil si no hay sesión válida).
func (a *App) sessionFor(r *http.Request) (*SessionUser, *time.Time, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" || a.DB == nil {
		return nil, nil, nil
	}
	u := &SessionUser{}
	var photo *string
	var exp time.Time
	err = a.DB.QueryRow(r.Context(), `SELECT u.id::text, u.full_name, u.alias, u.email, u.user_type, u.photo, s.expires_at
		FROM admin.sessions s JOIN admin.users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > now() AND u.active`, tokenHash(c.Value)).
		Scan(&u.ID, &u.FullName, &u.Alias, &u.Email, &u.UserType, &photo, &exp)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if photo != nil {
		u.Photo = *photo
	}
	return u, &exp, nil
}

// Authed exige una sesión válida; roles vacíos = cualquier tipo de usuario.
func (a *App) Authed(types ...string) httpx.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			u, _, err := a.sessionFor(r)
			if err != nil {
				httpx.DBError(w, err)
				return
			}
			if u == nil {
				httpx.Error(w, http.StatusUnauthorized, "Ingresa para continuar")
				return
			}
			if len(types) > 0 && !contains(types, u.UserType) {
				httpx.Error(w, http.StatusForbidden, "No tienes permiso para esta sección")
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxUser{}, u)))
		})
	}
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (a *App) respondMe(w http.ResponseWriter, r *http.Request, userID string, expires time.Time) {
	u := &SessionUser{}
	var photo *string
	if err := a.DB.QueryRow(r.Context(), `SELECT id::text, full_name, alias, email, user_type, photo FROM admin.users
		WHERE id = $1`, userID).Scan(&u.ID, &u.FullName, &u.Alias, &u.Email, &u.UserType, &photo); err != nil {
		httpx.DBError(w, err)
		return
	}
	if photo != nil {
		u.Photo = *photo
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"user": u, "expires_at": expires})
}

// GET /api/auth/me → sesión actual (401 si no hay).
func (a *App) me(w http.ResponseWriter, r *http.Request) {
	u, exp, err := a.sessionFor(r)
	if err != nil {
		httpx.DBError(w, err)
		return
	}
	if u == nil {
		httpx.Error(w, http.StatusUnauthorized, "Sin sesión")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"user": u, "expires_at": exp})
}

// POST /api/auth/logout: cierra la sesión actual.
func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" && a.DB != nil {
		_, _ = a.DB.Exec(r.Context(), `UPDATE admin.sessions SET revoked_at = now() WHERE token_hash = $1 AND revoked_at IS NULL`,
			tokenHash(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: a.Cfg.CookieSecure, SameSite: http.SameSiteLaxMode})
	w.WriteHeader(http.StatusNoContent)
}
