package handlers

import (
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/vigiadevall/adminback/internal/httpx"
)

// GET /api/admin/settings — ejemplo de controlador con base de datos (admin.settings).
func (a *App) listSettings(w http.ResponseWriter, r *http.Request) {
	rows, err := a.DB.Query(r.Context(), `SELECT key, value, updated_at FROM admin.settings ORDER BY key`)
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
