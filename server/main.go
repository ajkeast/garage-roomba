package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

//go:embed web/*
var webFS embed.FS

const sessionCookieName = "gr_session"

type Server struct {
	store         *Store
	deviceToken   string
	adminPassword string
	sessionSecret []byte
	indexHTML     []byte
	loginHTML     []byte
}

func NewServer(store *Store, deviceToken, adminPassword, sessionSecret string) (*Server, error) {
	indexHTML, err := webFS.ReadFile("web/index.html")
	if err != nil {
		return nil, err
	}
	loginHTML, err := webFS.ReadFile("web/login.html")
	if err != nil {
		return nil, err
	}
	return &Server{
		store:         store,
		deviceToken:   deviceToken,
		adminPassword: adminPassword,
		sessionSecret: []byte(sessionSecret),
		indexHTML:     indexHTML,
		loginHTML:     loginHTML,
	}, nil
}

func (srv *Server) signSession(exp int64) string {
	payload := strconv.FormatInt(exp, 10)
	mac := hmac.New(sha256.New, srv.sessionSecret)
	mac.Write([]byte(payload))
	return payload + "." + hex.EncodeToString(mac.Sum(nil))
}

func (srv *Server) validSession(r *http.Request) bool {
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return false
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 2 {
		return false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	expected := srv.signSession(exp)
	return subtle.ConstantTimeCompare([]byte(c.Value), []byte(expected)) == 1
}

func (srv *Server) validDeviceToken(r *http.Request) bool {
	if srv.deviceToken == "" {
		return false
	}
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	const prefix = "Bearer "
	if !strings.HasPrefix(auth, prefix) {
		return false
	}
	tok := strings.TrimSpace(auth[len(prefix):])
	return subtle.ConstantTimeCompare([]byte(tok), []byte(srv.deviceToken)) == 1
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (srv *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		if srv.validSession(r) {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(srv.loginHTML)
	})

	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		pw := r.FormValue("password")
		if srv.adminPassword == "" || subtle.ConstantTimeCompare([]byte(pw), []byte(srv.adminPassword)) != 1 {
			http.Redirect(w, r, "/login?err=1", http.StatusSeeOther)
			return
		}
		exp := time.Now().Add(30 * 24 * time.Hour).Unix()
		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookieName,
			Value:    srv.signSession(exp),
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   30 * 24 * 3600,
		})
		http.Redirect(w, r, "/", http.StatusSeeOther)
	})

	mux.HandleFunc("POST /logout", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookieName,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			MaxAge:   -1,
		})
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	})

	mux.HandleFunc("POST /api/reading", func(w http.ResponseWriter, r *http.Request) {
		if !srv.validDeviceToken(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var in ReadingInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
		res, err := srv.store.ProcessReading(in)
		if err != nil {
			log.Printf("save state error: %v", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "save failed"})
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		if !srv.validSession(r) {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(srv.indexHTML)
	})

	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		if !srv.validSession(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		writeJSON(w, http.StatusOK, srv.store.Snapshot())
	})

	mux.HandleFunc("POST /api/toggle", func(w http.ResponseWriter, r *http.Request) {
		if !srv.validSession(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		var body struct {
			Enabled bool `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
		if err := srv.store.SetEnabled(body.Enabled); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, srv.store.Snapshot())
	})

	mux.HandleFunc("POST /api/clean-now", func(w http.ResponseWriter, r *http.Request) {
		if !srv.validSession(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		dryRun, err := srv.store.TriggerManualClean()
		resp := map[string]any{
			"ok":       err == nil,
			"dry_run":  dryRun,
			"snapshot": srv.store.Snapshot(),
		}
		if err != nil {
			resp["error"] = err.Error()
			writeJSON(w, http.StatusBadGateway, resp)
			return
		}
		writeJSON(w, http.StatusOK, resp)
	})

	mux.HandleFunc("POST /api/config", func(w http.ResponseWriter, r *http.Request) {
		if !srv.validSession(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		var next Config
		if err := json.NewDecoder(r.Body).Decode(&next); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
		if err := srv.store.UpdateConfig(next); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, srv.store.Snapshot())
	})

	return mux
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	port := envOr("PORT", "8085")
	dataPath := envOr("DATA_PATH", "/data/state.json")
	deviceToken := os.Getenv("DEVICE_TOKEN")
	adminPassword := os.Getenv("ADMIN_PASSWORD")
	sessionSecret := os.Getenv("SESSION_SECRET")
	webhookURL := os.Getenv("ALEXA_WEBHOOK_URL")
	webhookMethod := envOr("ALEXA_WEBHOOK_METHOD", "GET")

	if deviceToken == "" || adminPassword == "" || sessionSecret == "" {
		log.Fatal("DEVICE_TOKEN, ADMIN_PASSWORD, and SESSION_SECRET must be set")
	}

	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		log.Fatalf("load America/New_York timezone: %v", err)
	}

	store, err := NewStore(dataPath, DefaultConfig(webhookURL, webhookMethod), loc)
	if err != nil {
		log.Fatalf("init store: %v", err)
	}

	srv, err := NewServer(store, deviceToken, adminPassword, sessionSecret)
	if err != nil {
		log.Fatalf("init server: %v", err)
	}

	addr := fmt.Sprintf(":%s", port)
	log.Printf("garage-roomba listening on %s (state: %s)", addr, dataPath)
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           srv.Routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Fatal(httpSrv.ListenAndServe())
}
