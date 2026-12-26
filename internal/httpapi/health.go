package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"
)

const readyTimeout = 2 * time.Second

type readiness struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks"`
}

// handleHealth reports that the process is running. It ignores dependencies,
// so a database outage does not get the API restarted.
func handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleReady reports whether the API can do useful work.
func handleReady(db Pinger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), readyTimeout)
		defer cancel()

		w.Header().Set("Cache-Control", "no-store")
		if err := db.Ping(ctx); err != nil {
			slog.Warn("database not ready", "error", err)
			writeJSON(w, http.StatusServiceUnavailable,
				readiness{Status: "unavailable", Checks: map[string]string{"database": "unavailable"}})
			return
		}
		writeJSON(w, http.StatusOK,
			readiness{Status: "ok", Checks: map[string]string{"database": "ok"}})
	}
}
