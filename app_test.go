package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

func testApp(t *testing.T) *application {
	t.Helper()
	s, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.db.Close() })
	return &application{store: s, zone: time.UTC}
}

func scanTestFile(t *testing.T, app http.Handler, name, content string, quick bool) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("receipt", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(file, content); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/scan", &body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	request.Header.Set("HX-Request", "true")
	if quick {
		request.Header.Set("X-Quick-Entry", "1")
	}
	result := httptest.NewRecorder()
	app.ServeHTTP(result, request)
	return result
}

func hiddenField(t *testing.T, html, field string) string {
	t.Helper()
	matches := regexp.MustCompile(`name="` + field + `" value="([A-Z2-7]{26})"`).FindStringSubmatch(html)
	if len(matches) != 2 {
		t.Fatalf("champ %s introuvable", field)
	}
	return matches[1]
}

func TestScanSaveAndSplitReports(t *testing.T) {
	app := testApp(t)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer fake-key" {
			t.Error("requête OpenAI incorrecte")
		}
		var payload map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		input := string(payload["input"])
		if string(payload["store"]) != "false" || !strings.Contains(input, `"type":"input_file"`) ||
			!strings.Contains(input, `data:application/pdf;base64,`) || !strings.Contains(string(payload["text"]), `"strict":true`) {
			t.Error("le PDF doit être envoyé en ligne avec un schéma strict et store=false")
		}
		response := map[string]any{
			"status": "completed",
			"output": []any{map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text",
				"text": `{"merchant":"Costco","date":"2026-12-01","currency":"CAD","total_cents":12000,"category":"groceries","lines":[{"label":"Savon","amount_cents":3000}]}`}}}},
		}
		if err := json.NewEncoder(w).Encode(response); err != nil {
			t.Error(err)
		}
	}))
	defer mock.Close()
	app.scanner = &receiptScanner{key: "fake-key", model: "gpt-6-luna", endpoint: mock.URL + "/v1/responses", client: mock.Client()}
	handler := app.routes("")
	pdf := "%PDF-1.7\n%%EOF"
	result := scanTestFile(t, handler, "reçu.pdf", pdf, true)
	html := result.Body.String()
	if result.Code != http.StatusOK || !strings.Contains(html, `value="120.00"`) || !strings.Contains(html, `value="Costco"`) {
		t.Fatalf("le reçu n’a pas rempli le formulaire (HTTP %d)", result.Code)
	}
	if result.Header().Get("HX-Retarget") != "#quick-entry" || !strings.Contains(html, `name="quick_entry" value="1"`) ||
		!strings.Contains(html, `class="line-editor" open`) {
		t.Fatalf("l’import doit remplir la saisie directe et garder les lignes ouvertes")
	}
	id, receipt := hiddenField(t, html, "id"), hiddenField(t, html, "receipt_id")
	form := url.Values{"id": {id}, "receipt_id": {receipt}, "date": {"2026-12-01"}, "merchant": {"Costco"},
		"amount": {"120,00"}, "category": {"groceries"},
		"label": {"Savon"}, "line_amount": {"30,00"}, "line_category": {"home"}}
	post := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/transactions", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	form.Set("line_amount", "150")
	if invalid := post(); !strings.Contains(invalid.Body.String(), "dépassent le total") {
		t.Fatal("une ventilation au-delà du total doit être refusée")
	}
	form.Set("line_amount", "30,00")
	for i := 0; i < 2; i++ {
		if response := post(); response.Code != http.StatusSeeOther {
			t.Fatalf("enregistrement HTTP %d", response.Code)
		}
	}
	entries, err := app.store.all(t.Context())
	if err != nil || len(entries) != 1 {
		t.Fatalf("un reçu enregistré deux fois doit produire une transaction (lignes %d, erreur %v)", len(entries), err)
	}
	if entries[0].Kind != "expense" {
		t.Fatalf("type par défaut inattendu : %q", entries[0].Kind)
	}
	view := makeHistory(entries, time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC), "month", "home", "")
	if view.MonthAmount != dollars(12000) || len(view.Rows) != 1 || view.Rows[0].DisplayAmount != dollars(3000) ||
		len(view.Categories) != 2 || view.Categories[0].Amount != dollars(9000) {
		t.Fatalf("la ventilation ne totalise pas correctement : %+v", view)
	}
	request := httptest.NewRequest(http.MethodGet, "/receipts/"+receipt, nil)
	image := httptest.NewRecorder()
	handler.ServeHTTP(image, request)
	if image.Code != http.StatusOK || image.Body.String() != pdf || image.Header().Get("Content-Type") != "application/pdf" {
		t.Fatal("le PDF d’origine n’est pas accessible")
	}
}

func TestRejectedScanKeepsReceiptAndProtectsNetworkAccess(t *testing.T) {
	app := testApp(t)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !strings.Contains(string(body["input"]), `"type":"input_image"`) {
			t.Error("image absente de la requête")
		}
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer mock.Close()
	app.scanner = &receiptScanner{key: "fake", model: "gpt-6-luna", endpoint: mock.URL, client: mock.Client()}
	result := scanTestFile(t, app.routes(""), "receipt.jpg", "\xff\xd8\xff\xe0fake-jpeg", false)
	if !strings.Contains(result.Body.String(), "L’analyse n’a pas abouti") {
		t.Fatal("le formulaire de secours n’est pas affiché")
	}
	id := hiddenField(t, result.Body.String(), "receipt_id")
	if mime, err := app.store.receiptType(t.Context(), id); err != nil || mime != "image/jpeg" {
		t.Fatalf("pièce jointe perdue après l’échec : %s, %v", mime, err)
	}
	protected := app.routes("owner@example.com")
	for _, tc := range []struct {
		user, site string
		code       int
	}{{"", "", 403}, {"other@example.com", "", 403}, {"owner@example.com", "cross-site", 403},
		{"owner@example.com", "same-origin", 200}} {
		req := httptest.NewRequest(http.MethodPost, "/scan", nil)
		req.Header.Set("Tailscale-User-Login", tc.user)
		req.Header.Set("Sec-Fetch-Site", tc.site)
		w := httptest.NewRecorder()
		protected.ServeHTTP(w, req)
		if w.Code != tc.code {
			t.Errorf("identité %q, site %q : HTTP %d, attendu %d", tc.user, tc.site, w.Code, tc.code)
		}
	}
}

func TestHistoryUsesCompleteMonthsAndRefunds(t *testing.T) {
	now := time.Date(2026, time.December, 4, 0, 0, 0, 0, time.UTC)
	entries := []entry{
		{Date: "2026-09-15", Amount: "120", Kind: "expense", Category: "other"},
		{Date: "2026-10-07", Amount: "160", Kind: "expense", Category: "other"},
		{Date: "2026-10-10", Amount: "20", Kind: "refund", Category: "other"},
		{Date: "2026-11-10", Amount: "50", Kind: "transfer", Category: "other"},
		{Date: "2026-12-01", Amount: "350", Kind: "expense", Category: "other"},
	}
	view := makeHistory(entries, now, "year", "", "")
	if view.AverageAmount != dollars(7000) || view.AverageMonths != 2 || view.MonthAmount != dollars(35000) ||
		view.YearAmount != dollars(61000) || view.RollingAmount != "—" {
		t.Fatalf("rapport imprévu : %+v", view)
	}
	if len(view.Categories) != 1 || view.Categories[0].Amount != dollars(61000) || len(view.Rows) != 5 {
		t.Fatalf("ventilation imprévue : %+v", view)
	}
}

func TestHistoricalPeriod(t *testing.T) {
	now := time.Date(2026, time.December, 4, 0, 0, 0, 0, time.UTC)
	entries := []entry{
		{Date: "2026-01-02", Amount: "50", Kind: "expense", Category: "other"},
		{Date: "2026-12-01", Amount: "140", Kind: "expense", Category: "other"},
	}
	view := makeHistory(entries, now, "month", "", "2026-01")
	if view.PeriodAmount != dollars(5000) || view.MonthAmount != dollars(14000) || len(view.Rows) != 1 ||
		view.Previous != "2025-12" || view.Next != "2026-02" {
		t.Fatalf("période historique imprévue : %+v", view)
	}
}

func TestMoneyParsing(t *testing.T) {
	for _, test := range []struct {
		input string
		cents int64
	}{{"2 340,21", 234021}, {"35.3", 3530}, {"12", 1200}} {
		if value, err := parseAmount(test.input); err != nil || value != test.cents {
			t.Errorf("%q : %d, %v", test.input, value, err)
		}
	}
	for _, input := range []string{"12.345", "-6", "12,3.4", "999999999.99"} {
		if _, err := parseAmount(input); err == nil {
			t.Errorf("%q accepté à tort", input)
		}
	}
}
