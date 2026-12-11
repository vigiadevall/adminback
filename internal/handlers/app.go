// Package handlers define las rutas HTTP de adminback. Cada recurso nuevo va en su
// propio archivo (p.ej. companies.go) y se registra en Routes.
package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vigiadevall/adminback/internal/config"
	"github.com/vigiadevall/adminback/internal/httpx"
	"github.com/vigiadevall/adminback/internal/mail"
	"github.com/vigiadevall/adminback/internal/secret"
)

type App struct {
	DB   *pgxpool.Pool // nil si no hay DATABASE_URL
	Cfg  *config.Config
	Mail mail.Sender
	// Cifrado de credenciales de las bases de los clientes (nil si falta CREDENTIALS_KEY).
	Secrets *secret.Box
}

func (a *App) Routes() http.Handler {
	mux := http.NewServeMux()
	hasDB := func() bool { return a.DB != nil }

	mux.HandleFunc("GET /health", a.health)
	mux.HandleFunc("GET /api/health", a.health) // el front la consulta a través de su rewrite /api
	// authed: sesión válida (cualquier tipo); admin: solo tipo Admin.
	authed := func(h http.HandlerFunc, types ...string) http.Handler {
		return httpx.Chain(h, httpx.RequireDB(hasDB), a.Authed(types...))
	}

	// Acceso con código por correo (sesión de 5 días en cookie).
	// Límite por IP antes de tocar la base: 10 pedidos de código y 20 verificaciones cada 15 min.
	mux.Handle("POST /api/auth/request-code",
		httpx.Chain(http.HandlerFunc(a.requestCode), httpx.RateLimit(10, 15*time.Minute), httpx.RequireDB(hasDB)))
	mux.Handle("POST /api/auth/verify",
		httpx.Chain(http.HandlerFunc(a.verifyCode), httpx.RateLimit(20, 15*time.Minute), httpx.RequireDB(hasDB)))
	mux.HandleFunc("GET /api/auth/me", a.me)
	mux.HandleFunc("POST /api/auth/logout", a.logout)

	// Usuarios del panel (solo Admin).
	mux.Handle("GET /api/users", authed(a.listUsers, "admin"))
	mux.Handle("POST /api/users", authed(a.createUser, "admin"))
	mux.Handle("PUT /api/users/{id}", authed(a.updateUser, "admin"))

	// Clientes: lectura para cualquier usuario con sesión; crear y editar, Admin y Power.
	mux.Handle("GET /api/clients", authed(a.listClients))
	mux.Handle("GET /api/clients/{id}", authed(a.getClient))
	mux.Handle("POST /api/clients", authed(a.saveClient, "admin", "power"))
	mux.Handle("PUT /api/clients/{id}", authed(a.saveClient, "admin", "power"))

	// Catálogo de módulos (costos por plazo) y asignación a clientes con licencia.
	mux.Handle("GET /api/modules", authed(a.listModules))
	mux.Handle("POST /api/modules", authed(a.saveModule, "admin"))
	mux.Handle("PUT /api/modules/{id}", authed(a.saveModule, "admin"))
	mux.Handle("PUT /api/clients/{id}/database", authed(a.saveClientDatabase, "admin"))
	mux.Handle("DELETE /api/clients/{id}/database", authed(a.deleteClientDatabase, "admin"))
	mux.Handle("GET /api/clients/{id}/modules", authed(a.listClientModules))
	mux.Handle("POST /api/clients/{id}/modules", authed(a.assignModule, "admin"))
	mux.Handle("POST /api/client-modules/{id}/revoke", authed(a.revokeModule, "admin"))
	mux.Handle("POST /api/licenses/verify",
		httpx.Chain(http.HandlerFunc(a.verifyLicense), httpx.RateLimit(60, 15*time.Minute), httpx.RequireDB(hasDB)))

	mux.Handle("GET /api/admin/settings", authed(a.listSettings, "admin"))

	// Aquí se registrarán los demás controladores del panel.

	return httpx.Chain(mux, httpx.Recover, httpx.Logger, httpx.CORS(a.Cfg.CORSOrigins))
}

func (a *App) health(w http.ResponseWriter, r *http.Request) {
	dbStatus := "not_configured"
	if a.DB != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		dbStatus = "ok"
		if err := a.DB.Ping(ctx); err != nil {
			dbStatus = "down"
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok", "service": "adminback", "db": dbStatus})
}
