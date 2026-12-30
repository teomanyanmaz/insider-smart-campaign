// Package httpapi holds the HTTP routes of the API.
package httpapi

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
)

// Pinger reports whether the database can be reached.
type Pinger interface {
	Ping(ctx context.Context) error
}

// New returns the handler for the API and the Vue app found in web.
func New(db Pinger, audiences AudienceCounter, campaigns Campaigns, web fs.FS) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/healthz", allow(http.MethodGet, http.HandlerFunc(handleHealth)))
	mux.Handle("/readyz", allow(http.MethodGet, handleReady(db)))
	mux.Handle("/metrics", allow(http.MethodGet, handleMetrics(campaigns.Live)))
	mux.Handle("/api/segment/fields", allow(http.MethodGet, http.HandlerFunc(handleSegmentFields)))
	mux.Handle("/api/segment/preview", allow(http.MethodPost, handleSegmentPreview(audiences)))
	mux.Handle("/api/campaigns", allow(http.MethodPost, handleCreateCampaign(campaigns.Drafter)))
	mux.Handle("/api/campaigns/{id}", allow(http.MethodGet, handleOpenCampaign(campaigns.Store)))
	mux.Handle("POST /api/campaigns/{id}/content", handleWriteTexts(campaigns.Writer))
	mux.Handle("PUT /api/campaigns/{id}/content", handleSaveTexts(campaigns.Store))
	mux.HandleFunc("/api/campaigns/{id}/content", func(w http.ResponseWriter, _ *http.Request) {
		writeNotAllowed(w, "POST, PUT")
	})
	mux.Handle("/api/campaigns/{id}/channels", allow(http.MethodPut, handleSetChannels(campaigns.Store)))
	mux.Handle("/api/campaigns/{id}/rule", allow(http.MethodPut, handleSetRule(campaigns.Store)))
	mux.Handle("/api/campaigns/{id}/audience", allow(http.MethodPost, handlePreviewRule(campaigns.Store)))
	mux.Handle("/api/campaigns/{id}/approval", allow(http.MethodPost, handleApprove(campaigns.Store)))
	mux.Handle("/api/campaigns/{id}/messages", allow(http.MethodGet, handleMessages(campaigns.Store)))
	mux.Handle("/api/campaigns/{id}/unsupported/{index}", allow(http.MethodPut, handleSetIgnored(campaigns.Store)))
	mux.Handle("/api/campaigns/{id}/progress", allow(http.MethodGet, handleProgress(campaigns.Live)))
	mux.Handle("/api/dashboard", allow(http.MethodGet, handleCampaignList(campaigns.Live)))
	mux.Handle("/api/dashboard/events", allow(http.MethodGet, handleDashboard(campaigns.Live)))
	mux.Handle("/api/people", allow(http.MethodGet, handlePeople(campaigns.People)))
	mux.Handle("/api/people/{id}/consent/{channel}", allow(http.MethodPut, handleSetConsent(campaigns.People)))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	mux.Handle("/", allow(http.MethodGet, serveApp(web)))

	// There is no login, so another website open in the same browser could
	// otherwise change data here.
	protection := http.NewCrossOriginProtection()
	protection.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusForbidden, "cross-origin request rejected")
	}))
	return securityHeaders(protection.Handler(mux))
}

// allow answers methods other than the given one with 405. Allowing GET also
// allows HEAD. Method patterns such as "GET /healthz" can't do this, because
// "/" would catch the other methods.
func allow(method string, next http.Handler) http.Handler {
	allowed := method
	if method == http.MethodGet {
		allowed = "GET, HEAD"
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method && !(method == http.MethodGet && r.Method == http.MethodHead) {
			writeNotAllowed(w, allowed)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeNotAllowed(w http.ResponseWriter, allowed string) {
	w.Header().Set("Allow", allowed)
	writeError(w, http.StatusMethodNotAllowed, "method not allowed")
}

// serveApp serves static files. Paths without a file extension fall back to
// index.html so that Vue Router URLs survive a page reload.
func serveApp(web fs.FS) http.Handler {
	files := http.FileServerFS(web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name != "" && path.Ext(name) != "" {
			files.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, web, "index.html")
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy",
			"default-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Error("write response", "error", err)
	}
}
