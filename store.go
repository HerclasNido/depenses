package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

type store struct {
	db       *sql.DB
	receipts string
}

func openStore(dir string) (*store, error) {
	receipts := filepath.Join(dir, "receipts")
	if err := os.MkdirAll(receipts, 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "depenses.sqlite"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
		PRAGMA foreign_keys = ON;
		PRAGMA busy_timeout = 5000;
		CREATE TABLE IF NOT EXISTS receipts (
			id TEXT PRIMARY KEY,
			mime TEXT NOT NULL,
			created_at INTEGER NOT NULL
		);
		CREATE TABLE IF NOT EXISTS transactions (
			id TEXT PRIMARY KEY,
			merchant TEXT NOT NULL,
			date TEXT NOT NULL,
			amount_cents INTEGER NOT NULL CHECK(amount_cents > 0),
			category TEXT NOT NULL,
			kind TEXT NOT NULL CHECK(kind IN ('expense','refund','transfer')),
			receipt_id TEXT UNIQUE REFERENCES receipts(id),
			lines_json TEXT NOT NULL,
			created_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS transactions_date ON transactions(date DESC, created_at DESC);
	`)
	if err != nil {
		db.Close()
		return nil, err
	}
	s := &store{db: db, receipts: receipts}
	if err := s.pruneDrafts(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *store) pruneDrafts() error {
	rows, err := s.db.Query(`DELETE FROM receipts
		WHERE created_at < ? AND NOT EXISTS (SELECT 1 FROM transactions WHERE receipt_id = receipts.id)
		RETURNING id`, time.Now().Add(-24*time.Hour).Unix())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(s.receipts, id)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return rows.Err()
}

func (s *store) addReceipt(ctx context.Context, mime string, data []byte) (string, error) {
	id := newID()
	path := filepath.Join(s.receipts, id)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	_, writeErr := f.Write(data)
	err = errors.Join(writeErr, f.Close())
	if err == nil {
		_, err = s.db.ExecContext(ctx, "INSERT INTO receipts VALUES (?, ?, ?)", id, mime, time.Now().Unix())
	}
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return id, nil
}

func (s *store) receiptType(ctx context.Context, id string) (string, error) {
	if !validID(id) {
		return "", sql.ErrNoRows
	}
	var mime string
	err := s.db.QueryRowContext(ctx, "SELECT mime FROM receipts WHERE id = ?", id).Scan(&mime)
	return mime, err
}

func validID(id string) bool {
	if len(id) != 26 {
		return false
	}
	for _, c := range id {
		if !(c >= 'A' && c <= 'Z' || c >= '2' && c <= '7') {
			return false
		}
	}
	return true
}

func (s *store) save(ctx context.Context, e entry, editing bool) error {
	amount, _ := parseAmount(e.Amount)
	lines, err := json.Marshal(e.Lines)
	if err != nil {
		return err
	}
	if editing {
		result, err := s.db.ExecContext(ctx, `UPDATE transactions SET merchant=?, date=?, amount_cents=?, category=?, lines_json=? WHERE id=?`,
			e.Merchant, e.Date, amount, e.Category, string(lines), e.ID)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			return errors.Join(sql.ErrNoRows, err)
		}
		return nil
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO transactions
		(id, merchant, date, amount_cents, category, kind, receipt_id, lines_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?, ?)
		ON CONFLICT(id) DO NOTHING`,
		e.ID, e.Merchant, e.Date, amount, e.Category, e.Kind, e.ReceiptID, string(lines), time.Now().Unix())
	return err
}

const selectEntries = `SELECT id, merchant, date, amount_cents, category, kind, COALESCE(receipt_id, ''), lines_json FROM transactions`

func readEntry(row interface{ Scan(...any) error }) (entry, error) {
	var e entry
	var amount int64
	var lines string
	err := row.Scan(&e.ID, &e.Merchant, &e.Date, &amount, &e.Category, &e.Kind, &e.ReceiptID, &lines)
	if err != nil {
		return e, err
	}
	e.Amount = inputMoney(amount)
	return e, json.Unmarshal([]byte(lines), &e.Lines)
}

func (s *store) get(ctx context.Context, id string) (entry, error) {
	return readEntry(s.db.QueryRowContext(ctx, selectEntries+" WHERE id = ?", id))
}

func (s *store) all(ctx context.Context) ([]entry, error) {
	rows, err := s.db.QueryContext(ctx, selectEntries+" ORDER BY date DESC, created_at DESC, id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []entry
	for rows.Next() {
		e, err := readEntry(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}
