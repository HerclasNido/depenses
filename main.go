package main

import (
	"crypto/rand"
	"embed"
	"encoding/base32"
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/joho/godotenv"
)

//go:embed static
var assets embed.FS

type application struct {
	store   *store
	scanner *receiptScanner
	zone    *time.Location
}

func main() {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Fatal("Lecture du .env : ", err)
	}

	zone, err := time.LoadLocation("America/Toronto")
	if err != nil {
		log.Fatal(err)
	}

	key := strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
	if dir := os.Getenv("CREDENTIALS_DIRECTORY"); dir != "" {
		credential, err := os.ReadFile(filepath.Join(dir, "openai_api_key"))
		if err == nil {
			key = strings.TrimSpace(string(credential))
		} else if !errors.Is(err, os.ErrNotExist) {
			log.Fatal("Lecture de la clé OpenAI : ", err)
		}
	}

	store, err := openStore(setting("APP_DATA_DIR", "./data"))
	if err != nil {
		log.Fatal(err)
	}
	defer store.db.Close()

	app := &application{store: store, zone: zone}
	if key != "" {
		app.scanner = &receiptScanner{
			key: key, model: setting("OPENAI_MODEL", "gpt-6-luna"),
			endpoint: "https://api.openai.com/v1/responses",
			client: &http.Client{Timeout: 65 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			}},
		}
	}

	addr := setting("APP_ADDR", "127.0.0.1:3000")
	host, _, err := net.SplitHostPort(addr)
	if err != nil || (host != "127.0.0.1" && host != "::1") {
		log.Fatal("APP_ADDR doit être une adresse de bouclage, par exemple 127.0.0.1:3000.")
	}

	handler := app.routes(strings.TrimSpace(os.Getenv("APP_TAILSCALE_LOGIN")))
	server := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 25 * time.Second, WriteTimeout: 95 * time.Second, IdleTimeout: 60 * time.Second}
	log.Printf("Dépenses sur http://%s", addr)
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Print(err)
	}
}

func setting(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func (app *application) routes(tailscaleLogin string) http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(assets, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /{$}", app.home)
	mux.HandleFunc("GET /manual", app.manual)
	mux.HandleFunc("POST /scan", app.scan)
	mux.HandleFunc("POST /transactions", app.save)
	mux.HandleFunc("GET /transactions", app.history)
	mux.HandleFunc("GET /transactions/{id}", app.edit)
	mux.HandleFunc("POST /transactions/{id}", app.save)
	mux.HandleFunc("GET /receipts/{id}", app.receipt)

	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; img-src 'self' blob:; object-src 'none'; base-uri 'none'; frame-ancestors 'self'; form-action 'self'")
		w.Header().Set("Cache-Control", "no-store")
		if tailscaleLogin != "" && !strings.EqualFold(r.Header.Get("Tailscale-User-Login"), tailscaleLogin) {
			http.Error(w, "Accès réservé.", http.StatusForbidden)
			return
		}
		protected.ServeHTTP(w, r)
	})
}

func newID() string {
	var random [16]byte
	rand.Read(random[:])
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(random[:])
}
