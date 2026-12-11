// Handler serverless, solo si el preset de Vercel es Other.
// Con "framework": "go" (vercel.json) Vercel ignora este archivo y ejecuta cmd/server.
package handler

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/vigiadevall/adminback/internal/bootstrap"
	"github.com/vigiadevall/adminback/internal/config"
	"github.com/vigiadevall/adminback/internal/httpx"
)

var (
	mu  sync.Mutex
	app *bootstrap.App
)

// load arma la app una vez por instancia (arranque en frío). Si falla, se reintenta en
// la siguiente petición en vez de dejar la instancia inservible.
func load() (*bootstrap.App, error) {
	mu.Lock()
	defer mu.Unlock()
	if app != nil {
		return app, nil
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	a, err := bootstrap.New(ctx, cfg)
	if err != nil {
		return nil, err
	}
	app = a
	return app, nil
}

// Handler es el punto de entrada que invoca Vercel.
func Handler(w http.ResponseWriter, r *http.Request) {
	a, err := load()
	if err != nil {
		slog.Error("no se pudo iniciar adminback", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "El servicio no está disponible. Intenta de nuevo en unos segundos.")
		return
	}
	a.Handler.ServeHTTP(w, r)
}
