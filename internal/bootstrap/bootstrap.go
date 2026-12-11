// Package bootstrap arma adminback para los dos modos de ejecución:
//   - servidor (cmd/server): Docker o local, proceso de larga duración.
//   - serverless (api/index.go): función de Vercel, una instancia por arranque en frío.
package bootstrap

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vigiadevall/adminback/internal/config"
	"github.com/vigiadevall/adminback/internal/db"
	"github.com/vigiadevall/adminback/internal/handlers"
	"github.com/vigiadevall/adminback/internal/mail"
	"github.com/vigiadevall/adminback/internal/secret"
)

// App lista para servir.
type App struct {
	Cfg     *config.Config
	Handler http.Handler
	Pool    *pgxpool.Pool
	App     *handlers.App
}

func (a *App) Close() {
	if a.Pool != nil {
		a.Pool.Close()
	}
}

// New conecta la base (la "pooled" si está definida) y, si cfg.MigrateOnStart, migra
// con la conexión directa. Sin DATABASE_URL arranca igual (solo /health responde).
func New(ctx context.Context, cfg *config.Config) (*App, error) {
	box, err := secret.New(cfg.CredentialsKey)
	if err != nil {
		return nil, err
	}
	if box == nil {
		slog.Warn("CREDENTIALS_KEY no configurada: no se podrán guardar las credenciales de las bases de los clientes")
	}
	app := &handlers.App{Cfg: cfg, Secrets: box, Mail: mail.New(mail.Config{Host: cfg.SMTPHost, Port: cfg.SMTPPort,
		From: cfg.MailFrom, Password: cfg.MailPassword, FromName: cfg.MailFromName})}
	out := &App{Cfg: cfg}
	if cfg.DatabaseURL == "" && cfg.DatabasePooledURL == "" {
		slog.Warn("DATABASE_URL no configurado: adminback arranca sin base de datos")
	} else {
		if cfg.MigrateOnStart {
			if err := Migrate(ctx, cfg); err != nil {
				return nil, err
			}
		}
		pool, err := db.Connect(ctx, cfg.RuntimeDatabaseURL(), db.Options{MaxConns: cfg.DBMaxConns, Pooled: cfg.UsesPooler()})
		if err != nil {
			return nil, err
		}
		app.DB, out.Pool = pool, pool
	}
	out.Handler = app.Routes()
	out.App = app
	return out, nil
}

// Migrate aplica las migraciones con la conexión DIRECTA (DATABASE_URL): el bloqueo de
// migraciones es de sesión y no funciona a través de un pooler.
func Migrate(ctx context.Context, cfg *config.Config) error {
	pool, err := db.Connect(ctx, cfg.DatabaseURL, db.Options{MaxConns: 2})
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		return err
	}
	return seedAdmin(ctx, pool, cfg)
}

// seedAdmin crea el primer usuario Admin (ADMIN_SEED_*) si aún no hay ninguno.
func seedAdmin(ctx context.Context, pool *pgxpool.Pool, cfg *config.Config) error {
	if cfg.SeedAdminEmail == "" || cfg.SeedAdminAlias == "" {
		return nil
	}
	name := cfg.SeedAdminName
	if name == "" {
		name = cfg.SeedAdminAlias
	}
	tag, err := pool.Exec(ctx, `INSERT INTO admin.users (full_name, alias, email, user_type)
		SELECT $1, $2, lower($3), 'admin' WHERE NOT EXISTS (SELECT 1 FROM admin.users)`,
		name, cfg.SeedAdminAlias, cfg.SeedAdminEmail)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		slog.Info("primer administrador creado", "alias", cfg.SeedAdminAlias)
	}
	return nil
}
