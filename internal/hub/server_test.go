package hub

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dubhe/vibefuel/internal/config"
)

func TestServerEndpointsAndDualMetricModes(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("VIBEFUEL_CACHE_DIR", tmp+"/cache")

	cfg := config.Default()
	cfg.CacheDir = tmp + "/cache"
	cfg.General.Language = "en"
	cfg.General.Timezone = "UTC"

	col := NewCollector(cfg)
	srv := NewServer(col)
	h := srv.Handler()

	// 1. UI HTML endpoints (/ and /popover)
	for _, path := range []string{"/", "/popover"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "VibeFuel") {
			t.Fatalf("GET %s failed: code=%d", path, rec.Code)
		}
	}

	// 2. Toggle metric_mode between "remaining" and "used" and verify /api/quotas + /api/menubar + /api/ledger
	for _, mode := range []string{"remaining", "used"} {
		body := `{"metric_mode":"` + mode + `","mode":"bars"}`
		preq := httptest.NewRequest(http.MethodPost, "/api/menubar/prefs", bytes.NewBufferString(body))
		prec := httptest.NewRecorder()
		h.ServeHTTP(prec, preq)
		if prec.Code != http.StatusOK {
			t.Fatalf("POST /api/menubar/prefs (%s) code=%d", mode, prec.Code)
		}

		for _, apiPath := range []string{"/api/quotas", "/api/menubar", "/api/ledger"} {
			req := httptest.NewRequest(http.MethodGet, apiPath, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s code=%d", apiPath, rec.Code)
			}
			raw := rec.Body.String()
			if strings.Contains(raw, "NaN") || strings.Contains(raw, "undefined") {
				t.Fatalf("GET %s contained invalid numeric output: %s", apiPath, raw)
			}
			var decoded map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
				t.Fatalf("GET %s invalid JSON: %v", apiPath, err)
			}
		}
	}
}
