package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dubhe/vibefuel/internal/entitlement"
	"github.com/dubhe/vibefuel/internal/ledger"
	"github.com/dubhe/vibefuel/internal/version"
	"github.com/dubhe/vibefuel/internal/web"
)

type Server struct {
	collector *Collector
}

func NewServer(collector *Collector) *Server {
	return &Server{collector: collector}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleUI(false))
	mux.HandleFunc("/popover", s.handleUI(true))
	mux.HandleFunc("/api/quotas", s.handleQuotas)
	mux.HandleFunc("/api/refresh", s.handleRefresh)
	mux.HandleFunc("/api/ledger", s.handleLedger)
	mux.HandleFunc("/api/menubar", s.handleMenuBar)
	mux.HandleFunc("/api/menubar/prefs", s.handleMenuBarPrefs)
	mux.HandleFunc("/api/license/activate", s.handleLicenseActivate)
	mux.HandleFunc("/api/license/deactivate", s.handleLicenseDeactivate)
	mux.HandleFunc("/api/archive", s.handleArchiveStatus)
	mux.HandleFunc("/api/archive/sync", s.handleArchiveSync)
	mux.HandleFunc("/api/version", s.handleVersion)
	return mux
}

func (s *Server) handleUI(popover bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !popover && r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(web.IndexHTML())
	}
}

func (s *Server) handleQuotas(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"
	snap := s.collector.Collect(r.Context(), force)
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	snap := s.collector.Collect(r.Context(), true)
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleLedger(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	maxSess := 80
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 && n <= 500 {
		maxSess = n
	}
	rep := s.collector.Scanner().BuildReport(r.Context(), time.Now(), ledger.FilterOptions{
		HostFilter:     q.Get("host"),
		ProviderFilter: q.Get("provider"),
		SearchQuery:    q.Get("q"),
		MaxSessions:    maxSess,
	})
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleMenuBar(w http.ResponseWriter, r *http.Request) {
	snap := s.collector.Collect(r.Context(), false)
	payload := BuildMenuBarPayload(snap)
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleMenuBarPrefs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var req struct {
		Mode       string `json:"mode"`
		MetricMode string `json:"metric_mode"`
		LicenseKey string `json:"license_key"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	s.collector.UpdateDisplayPrefs(req.MetricMode, req.Mode, req.LicenseKey)
	snap := s.collector.Collect(context.Background(), true)
	writeJSON(w, http.StatusOK, BuildMenuBarPayload(snap))
}

func (s *Server) handleLicenseActivate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var req struct {
		LicenseKey string `json:"license_key"`
		Endpoint   string `json:"endpoint"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	cfg := s.collector.Config()
	ep := strings.TrimSpace(req.Endpoint)
	if ep == "" {
		ep = cfg.Entitlement.ActivationURL
	}
	stored, lease, err := entitlement.ActivateLicense(
		r.Context(),
		filepath.Dir(cfg.ConfigPath),
		ep,
		req.LicenseKey,
		entitlement.LocalDeviceID(),
		cfg.General.HostLabel,
	)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	s.collector.UpdateDisplayPrefs("", "", stored.LeaseToken)
	snap := s.collector.Collect(context.Background(), true)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"tier":        lease.Tier,
		"device_id":   stored.DeviceID,
		"entitlement": snap.Entitlement,
	})
}

func (s *Server) handleLicenseDeactivate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	cfg := s.collector.Config()
	if err := entitlement.DeactivateLicense(r.Context(), filepath.Dir(cfg.ConfigPath), cfg.Entitlement.ActivationURL); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	s.collector.ClearRuntimeLicenseKey()
	snap := s.collector.Collect(context.Background(), true)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"entitlement": snap.Entitlement,
	})
}

func (s *Server) handleArchiveStatus(w http.ResponseWriter, _ *http.Request) {
	vs, err := s.collector.InspectArchive()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, vs)
}

func (s *Server) handleArchiveSync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var req struct {
		DestDir string `json:"dest_dir"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	sum, err := s.collector.SyncArchiveNow(req.DestDir)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_ = s.collector.Collect(context.Background(), true)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"summary": sum,
	})
}

func (s *Server) handleVersion(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"app":        version.AppName,
		"version":    version.Tag(),
		"commit":     version.Commit,
		"build_time": version.BuildTime,
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
