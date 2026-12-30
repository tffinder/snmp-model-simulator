package web

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strings"

	"github.com/tffinder/snmp-model-simulator/internal/agent"
	"github.com/tffinder/snmp-model-simulator/internal/config"
	"github.com/tffinder/snmp-model-simulator/internal/model"
)

//go:embed static/*
var assets embed.FS

func Handler(m *agent.Manager, version, token string) http.Handler {
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	failure := func(w http.ResponseWriter, err error) {
		reply(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		statuses := m.Status()
		running := 0
		for _, s := range statuses {
			if s.Running {
				running++
			}
		}
		reply(w, 200, map[string]any{"status": "ok", "version": version, "devices": len(statuses), "running": running})
	})
	mux.HandleFunc("GET /api/profiles", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, model.Profiles()) })
	mux.HandleFunc("GET /api/scenarios", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, config.Scenarios) })
	mux.HandleFunc("GET /api/devices", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, m.Status()) })
	mux.HandleFunc("GET /api/config", func(w http.ResponseWriter, r *http.Request) {
		cfg, tag := m.ConfigWithETag()
		w.Header().Set("ETag", tag)
		reply(w, 200, cfg)
	})
	mux.HandleFunc("PUT /api/config", func(w http.ResponseWriter, r *http.Request) {
		c, err := config.Decode(http.MaxBytesReader(w, r.Body, config.MaxBytes))
		if err == nil {
			err = m.ApplyIfMatch(c, r.Header.Get("If-Match"))
			if errors.Is(err, agent.ErrConfigChanged) {
				reply(w, http.StatusPreconditionFailed, map[string]string{"error": err.Error()})
				return
			}
		}
		if err != nil {
			failure(w, err)
			return
		}
		reply(w, 200, map[string]bool{"ok": true})
	})
	decode := func(w http.ResponseWriter, r *http.Request, v any) error {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if err := dec.Decode(v); err != nil {
			return err
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			return fmt.Errorf("body must contain one JSON object")
		}
		return nil
	}
	mux.HandleFunc("POST /api/devices/{id}/scenario", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Scenario string `json:"scenario"`
		}
		if err := decode(w, r, &body); err != nil {
			failure(w, err)
			return
		}
		if err := m.SetScenario(r.PathValue("id"), body.Scenario); err != nil {
			failure(w, err)
			return
		}
		reply(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/devices/{id}/state", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Enabled *bool `json:"enabled"`
		}
		if err := decode(w, r, &body); err != nil {
			failure(w, err)
			return
		}
		if body.Enabled == nil {
			failure(w, fmt.Errorf("enabled is required"))
			return
		}
		if err := m.SetEnabled(r.PathValue("id"), *body.Enabled); err != nil {
			failure(w, err)
			return
		}
		reply(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 404, map[string]string{"error": "API route not found"})
	})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		for _, s := range m.Status() {
			labels := fmt.Sprintf("{device=%q,profile=%q}", s.ID, s.Profile)
			fmt.Fprintf(w, "snmpsim_requests_total%s %d\nsnmpsim_responses_total%s %d\nsnmpsim_dropped_total%s %d\nsnmpsim_errors_total%s %d\nsnmpsim_in_bps%s %.3f\nsnmpsim_out_bps%s %.3f\nsnmpsim_cpu_percent%s %.3f\n", labels, s.Requests, labels, s.Responses, labels, s.Dropped, labels, s.Errors, labels, s.Metrics.InBps, labels, s.Metrics.OutBps, labels, s.Metrics.CPUPercent)
		}
	})
	static, _ := fs.Sub(assets, "static")
	mux.Handle("/", http.FileServer(http.FS(static)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'")
		protected := (strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/health") || r.URL.Path == "/metrics"
		if protected {
			w.Header().Set("Cache-Control", "no-store")
			if token != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
				reply(w, 401, map[string]string{"error": "API token required"})
				return
			}
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			if origin := r.Header.Get("Origin"); origin != "" {
				u, err := url.Parse(origin)
				scheme := "http"
				if r.TLS != nil {
					scheme = "https"
				}
				if err != nil || u.Host != r.Host || u.Scheme != scheme || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
					reply(w, 403, map[string]string{"error": "cross-origin writes are not allowed"})
					return
				}
			}
		}
		mux.ServeHTTP(w, r)
	})
}
