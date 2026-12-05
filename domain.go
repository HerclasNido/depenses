package main

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type category struct{ ID, Name string }

var categories = []category{
	{"housing", "Logement"}, {"groceries", "Épicerie"}, {"restaurants", "Restaurants et cafés"},
	{"home", "Produits ménagers"}, {"transport", "Transport"}, {"utilities", "Services et abonnements"},
	{"health", "Santé"}, {"pets", "Animaux"}, {"insurance", "Assurances"}, {"clothing", "Vêtements"},
	{"leisure", "Loisirs"}, {"travel", "Voyages"}, {"gifts", "Cadeaux et dons"},
	{"fees", "Frais et intérêts"}, {"other", "Autre"},
}

func categoryName(id string) string {
	for _, item := range categories {
		if item.ID == id {
			return item.Name
		}
	}
	return ""
}

type line struct {
	Label    string
	Amount   string
	Override string
}

type entry struct {
	ID, Merchant, Date, Amount, Category, Kind, ReceiptID string
	Lines                                                 []line
}

type reviewedForm struct {
	Entry       entry
	Error       string
	Notice      string
	ReceiptType string
	Editing     bool
	QuickEntry  bool
}

const maxCents int64 = 9999999999

func parseAmount(raw string) (int64, error) {
	bad := fmt.Errorf("montant invalide")
	raw = strings.TrimSpace(raw)
	raw = strings.NewReplacer(" ", "", "\u00a0", "", "\u202f", "", ",", ".").Replace(raw)
	whole, decimal, hasDecimal := strings.Cut(raw, ".")
	if whole == "" || (hasDecimal && (len(decimal) == 0 || len(decimal) > 2)) {
		return 0, bad
	}
	for _, c := range whole + decimal {
		if c < '0' || c > '9' {
			return 0, bad
		}
	}
	main, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || main > maxCents/100 {
		return 0, bad
	}
	frac := int64(0)
	if hasDecimal {
		if len(decimal) == 1 {
			decimal += "0"
		}
		frac, _ = strconv.ParseInt(decimal, 10, 64)
	}
	return main*100 + frac, nil
}

func inputMoney(cents int64) string {
	return fmt.Sprintf("%d.%02d", cents/100, cents%100)
}

func dollars(cents int64) string {
	sign := ""
	if cents < 0 {
		sign = "−"
		cents = -cents
	}
	whole := strconv.FormatInt(cents/100, 10)
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "\u202f" + whole[i:]
	}
	return fmt.Sprintf("%s%s,%02d\u00a0$", sign, whole, cents%100)
}

func parseEntry(form url.Values) (entry, error) {
	e := entry{ID: form.Get("id"), Date: form.Get("date"), Merchant: strings.TrimSpace(form.Get("merchant")),
		Amount: strings.TrimSpace(form.Get("amount")), Category: form.Get("category"), Kind: "expense",
		ReceiptID: form.Get("receipt_id")}
	names, amounts, overrides := form["label"], form["line_amount"], form["line_category"]
	for i, name := range names {
		var l line
		l.Label = strings.TrimSpace(name)
		if i < len(amounts) {
			l.Amount = strings.TrimSpace(amounts[i])
		}
		if i < len(overrides) {
			l.Override = overrides[i]
		}
		if l.Label != "" || l.Amount != "" || l.Override != "" {
			e.Lines = append(e.Lines, l)
		}
	}
	if e.Merchant == "" || len(e.Merchant) > 200 {
		return e, fmt.Errorf("Indique un commerçant ou une description (200 caractères maximum).")
	}
	date, err := time.Parse(time.DateOnly, e.Date)
	if err != nil || date.Year() < 1900 || date.Year() > 9999 {
		return e, fmt.Errorf("Vérifie la date de la transaction.")
	}
	total, err := parseAmount(e.Amount)
	if err != nil || total <= 0 {
		return e, fmt.Errorf("Indique un montant positif en dollars canadiens.")
	}
	if categoryName(e.Category) == "" {
		e.Category = "other"
	}
	if len(e.Lines) > 250 {
		return e, fmt.Errorf("Un reçu peut contenir jusqu’à 250 articles.")
	}
	var allocated int64
	for i, l := range e.Lines {
		if l.Label == "" || len(l.Label) > 300 {
			return e, fmt.Errorf("Vérifie le nom de l’article %d.", i+1)
		}
		var amount int64
		if l.Amount != "" || l.Override != "" {
			amount, err = parseAmount(l.Amount)
			if err != nil {
				return e, fmt.Errorf("Vérifie le montant de l’article %d.", i+1)
			}
		}
		if l.Override != "" {
			if categoryName(l.Override) == "" {
				return e, fmt.Errorf("Vérifie la catégorie de l’article %d.", i+1)
			}
			if l.Override != e.Category {
				allocated += amount
			}
		}
	}
	if allocated > total {
		return e, fmt.Errorf("Les montants attribués à d’autres catégories dépassent le total du reçu.")
	}
	return e, nil
}
