package main

import (
	"database/sql"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/a-h/templ"
)

const maxReceipt = 12 << 20

func render(w http.ResponseWriter, r *http.Request, page templ.Component) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := page.Render(r.Context(), w); err != nil {
		log.Print("Rendu : ", err)
	}
}

func isHX(r *http.Request) bool { return r.Header.Get("HX-Request") == "true" }

func (app *application) fresh(r *http.Request) entry {
	return entry{ID: newID(), Date: time.Now().In(app.zone).Format(time.DateOnly), Kind: "expense"}
}

func (app *application) home(w http.ResponseWriter, r *http.Request) {
	page := app.capture(r, r.URL.Query().Get("saved") == "1", "")
	render(w, r, layout("add", page))
}

func (app *application) capture(r *http.Request, saved bool, message string) templ.Component {
	return capturePage(saved, message, app.scanner != nil, reviewedForm{Entry: app.fresh(r), QuickEntry: true})
}

func (app *application) showForm(w http.ResponseWriter, r *http.Request, data reviewedForm) {
	if isHX(r) {
		if data.QuickEntry {
			render(w, r, entryForm(data))
		} else {
			render(w, r, reviewForm(data))
		}
		return
	}
	data.QuickEntry = false
	tab := "add"
	if data.Editing {
		tab = "history"
	}
	render(w, r, layout(tab, reviewForm(data)))
}

func (app *application) manual(w http.ResponseWriter, r *http.Request) {
	app.showForm(w, r, reviewedForm{Entry: app.fresh(r)})
}

func (app *application) scan(w http.ResponseWriter, r *http.Request) {
	quick := isHX(r) && r.Header.Get("X-Quick-Entry") == "1"
	fail := func(message string) {
		if quick {
			w.Header().Set("HX-Retarget", "#import-error")
			render(w, r, importError(message))
			return
		}
		page := app.capture(r, false, message)
		if isHX(r) {
			render(w, r, page)
			return
		}
		render(w, r, layout("add", page))
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxReceipt+(128<<10))
	if err := r.ParseMultipartForm(2 << 20); err != nil {
		fail("Le fichier est illisible ou dépasse 12 Mo.")
		return
	}
	defer r.MultipartForm.RemoveAll()
	file, _, err := r.FormFile("receipt")
	if err != nil {
		fail("Prends une photo ou choisis un fichier.")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxReceipt+1))
	if err != nil || len(data) > maxReceipt {
		fail("Impossible de lire le fichier. La taille maximale est de 12 Mo.")
		return
	}
	mime := http.DetectContentType(data)
	switch mime {
	case "application/pdf", "image/jpeg", "image/png", "image/webp":
	default:
		fail("Choisis une image JPEG, PNG, WebP ou un PDF.")
		return
	}
	id, err := app.store.addReceipt(r.Context(), mime, data)
	if err != nil {
		log.Print("Réception du fichier : ", err)
		fail("Impossible de conserver le reçu. Réessaie.")
		return
	}
	draft := reviewedForm{Entry: app.fresh(r), ReceiptType: mime, QuickEntry: quick}
	draft.Entry.ReceiptID = id
	if app.scanner != nil {
		draft.Entry.Date = ""
		result, err := app.scanner.read(r.Context(), mime, data)
		if err != nil {
			log.Print("Analyse du reçu : ", err)
			draft.Notice = "L’analyse n’a pas abouti."
		} else {
			draft.Notice = result.apply(&draft.Entry)
		}
	}
	if quick {
		w.Header().Set("HX-Retarget", "#quick-entry")
	}
	app.showForm(w, r, draft)
}

func (app *application) edit(w http.ResponseWriter, r *http.Request) {
	e, err := app.store.get(r.Context(), r.PathValue("id"))
	if err != nil {
		app.dataError(w, r, err)
		return
	}
	mime := ""
	if e.ReceiptID != "" {
		mime, err = app.store.receiptType(r.Context(), e.ReceiptID)
		if err != nil {
			app.dataError(w, r, err)
			return
		}
	}
	app.showForm(w, r, reviewedForm{Entry: e, ReceiptType: mime, Editing: true})
}

func (app *application) save(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulaire invalide.", http.StatusBadRequest)
		return
	}
	e, validation := parseEntry(r.PostForm)
	editing := r.PathValue("id") != ""
	if editing {
		old, err := app.store.get(r.Context(), r.PathValue("id"))
		if err != nil {
			app.dataError(w, r, err)
			return
		}
		e.ID, e.ReceiptID = old.ID, old.ReceiptID
	} else if !validID(e.ID) {
		http.Error(w, "Formulaire expiré. Rouvre l’écran d’ajout.", http.StatusBadRequest)
		return
	}
	form := reviewedForm{Entry: e, Editing: editing, QuickEntry: !editing && r.PostForm.Get("quick_entry") == "1"}
	if e.ReceiptID != "" {
		mime, err := app.store.receiptType(r.Context(), e.ReceiptID)
		if err != nil {
			app.dataError(w, r, err)
			return
		}
		form.ReceiptType = mime
	}
	if validation != nil {
		form.Error = validation.Error()
		app.showForm(w, r, form)
		return
	}
	if err := app.store.save(r.Context(), e, editing); err != nil {
		log.Print("Enregistrement : ", err)
		form.Error = "Impossible d’enregistrer la transaction. Réessaie."
		app.showForm(w, r, form)
		return
	}
	destination := "/?saved=1"
	if editing {
		destination = "/transactions?period=all&saved=1"
	}
	if isHX(r) {
		w.Header().Set("HX-Redirect", destination)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, destination, http.StatusSeeOther)
}

func (app *application) history(w http.ResponseWriter, r *http.Request) {
	entries, err := app.store.all(r.Context())
	if err != nil {
		app.dataError(w, r, err)
		return
	}
	query := r.URL.Query()
	view := makeHistory(entries, time.Now().In(app.zone), query.Get("period"), query.Get("category"), query.Get("at"))
	render(w, r, layout("history", historyPage(view, query.Get("saved") == "1")))
}

func (app *application) receipt(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	mime, err := app.store.receiptType(r.Context(), id)
	if err != nil {
		app.dataError(w, r, err)
		return
	}
	file, err := os.Open(filepath.Join(app.store.receipts, id))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		app.dataError(w, r, err)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Disposition", "inline")
	http.ServeContent(w, r, "", time.Time{}, file)
}

func (app *application) dataError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	log.Print("Accès aux données : ", err)
	http.Error(w, "Une erreur est survenue.", http.StatusInternalServerError)
}
