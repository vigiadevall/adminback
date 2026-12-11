// Aplica las migraciones con la conexión directa (DATABASE_URL).
// En Vercel las funciones no migran al arrancar: ejecuta esto en cada despliegue
// (`go run ./cmd/migrate` con las variables de producción).
package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/vigiadevall/adminback/internal/bootstrap"
	"github.com/vigiadevall/adminback/internal/config"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("configuración", "err", err)
		os.Exit(1)
	}
	if cfg.DatabaseURL == "" {
		slog.Error("DATABASE_URL es requerido para migrar")
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := bootstrap.Migrate(ctx, cfg); err != nil {
		slog.Error("migración", "err", err)
		os.Exit(1)
	}
	slog.Info("migraciones al día")
}
