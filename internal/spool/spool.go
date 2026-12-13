package spool

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/payload"
	_ "modernc.org/sqlite"
)

var ErrCorrupt = errors.New("corrupt batch")

type Record struct {
	Domain string
	Batch  payload.Batch
}

type Spool struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS batches (
	id          TEXT PRIMARY KEY,
	domain      TEXT NOT NULL,
	payload     BLOB NOT NULL,
	quarantined INTEGER NOT NULL DEFAULT 0,
	created_at  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS handled (
	batch_id TEXT NOT NULL REFERENCES batches(id) ON DELETE CASCADE,
	address  TEXT NOT NULL,
	PRIMARY KEY (batch_id, address)
);
CREATE TABLE IF NOT EXISTS events (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	kind        TEXT NOT NULL,
	message_id  TEXT NOT NULL,
	provider_id TEXT NOT NULL DEFAULT '',
	severity    TEXT NOT NULL DEFAULT '',
	recipient   TEXT NOT NULL,
	occurred_at INTEGER NOT NULL,
	UNIQUE (kind, message_id, recipient)
);
CREATE TABLE IF NOT EXISTS suppressions (
	address    TEXT PRIMARY KEY,
	reason     TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS sent (
	message_id TEXT PRIMARY KEY,
	email_id   TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS events_by_time ON events (occurred_at, id);`

func Open(dir string) (*Spool, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	dsn := filepath.Join(dir, "queue.db") +
		"?_pragma=busy_timeout(5000)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=synchronous(FULL)" +
		"&_pragma=foreign_keys(ON)"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	if err := ensureColumns(db, "events", map[string]string{
		"provider_id": "TEXT NOT NULL DEFAULT ''",
		"severity":    "TEXT NOT NULL DEFAULT ''",
	}); err != nil {
		db.Close()
		return nil, err
	}
	return &Spool{db: db}, nil
}

func ensureColumns(db *sql.DB, table string, want map[string]string) error {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	defer rows.Close()

	have := map[string]bool{}
	for rows.Next() {
		var (
			cid     int
			name    string
			typ     string
			notnull int
			dflt    any
			pk      int
		)
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return err
		}
		have[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for name, definition := range want {
		if have[name] {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + name + ` ` + definition); err != nil {
			return err
		}
	}
	return nil
}

func (s *Spool) Close() error {
	return s.db.Close()
}

func (s *Spool) Put(id string, rec Record) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(
		`INSERT INTO batches (id, domain, payload, created_at) VALUES (?, ?, ?, ?)`,
		id, rec.Domain, data, time.Now().UnixNano(),
	)
	return err
}

func (s *Spool) Load(id string) (Record, error) {
	var data []byte
	err := s.db.QueryRow(
		`SELECT payload FROM batches WHERE id = ? AND quarantined = 0`, id,
	).Scan(&data)
	if err != nil {
		return Record{}, err
	}
	var rec Record
	if err := json.Unmarshal(data, &rec); err != nil {
		return Record{}, fmt.Errorf("%w: batch %s: %v", ErrCorrupt, id, err)
	}
	return rec, nil
}

func (s *Spool) Quarantine(id string) error {
	_, err := s.db.Exec(`UPDATE batches SET quarantined = 1 WHERE id = ?`, id)
	return err
}

func (s *Spool) Pending() ([]string, error) {
	rows, err := s.db.Query(
		`SELECT id FROM batches WHERE quarantined = 0 ORDER BY created_at`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Spool) Handled(id string) (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT address FROM handled WHERE batch_id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	handled := map[string]bool{}
	for rows.Next() {
		var addr string
		if err := rows.Scan(&addr); err != nil {
			return nil, err
		}
		handled[addr] = true
	}
	return handled, rows.Err()
}

func (s *Spool) MarkHandled(id, addr string) error {
	_, err := s.db.Exec(
		`INSERT OR IGNORE INTO handled (batch_id, address) VALUES (?, ?)`, id, addr,
	)
	return err
}

func (s *Spool) MarkDelivered(id, addr, messageID, emailID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(
		`INSERT OR IGNORE INTO handled (batch_id, address) VALUES (?, ?)`, id, addr,
	); err != nil {
		return err
	}
	if messageID != "" && emailID != "" {
		if _, err := tx.Exec(
			`INSERT OR REPLACE INTO sent (message_id, email_id, created_at) VALUES (?, ?, ?)`,
			trimID(messageID), emailID, time.Now().UnixNano(),
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Spool) Remove(id string) error {
	_, err := s.db.Exec(`DELETE FROM batches WHERE id = ?`, id)
	return err
}

func (s *Spool) RecordEvent(kind, messageID, providerID, severity, recipient string, at time.Time) error {
	_, err := s.db.Exec(
		`INSERT OR IGNORE INTO events (kind, message_id, provider_id, severity, recipient, occurred_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		kind, messageID, trimID(providerID), severity, NormalizeAddress(recipient), at.UnixNano(),
	)
	return err
}

func (s *Spool) RememberMessage(messageID, emailID string) error {
	_, err := s.db.Exec(
		`INSERT OR REPLACE INTO sent (message_id, email_id, created_at) VALUES (?, ?, ?)`,
		trimID(messageID), emailID, time.Now().UnixNano(),
	)
	return err
}

type EventQuery struct {
	Begin, End       int64
	Kinds            []string
	Ascending        bool
	AfterTS, AfterID int64
	Limit            int
}

type EventRow struct {
	ID         int64
	Kind       string
	Severity   string
	MessageID  string
	ProviderID string
	Recipient  string
	OccurredAt int64
	EmailID    string
}

func (s *Spool) Events(q EventQuery) ([]EventRow, error) {
	query := `SELECT e.id, e.kind, e.severity, e.message_id, e.provider_id, e.recipient, e.occurred_at, s.email_id
		FROM events e JOIN sent s ON s.message_id = e.provider_id
		WHERE 1 = 1`
	var args []any
	if q.Begin > 0 {
		query += ` AND e.occurred_at >= ?`
		args = append(args, q.Begin)
	}
	if q.End > 0 {
		query += ` AND e.occurred_at <= ?`
		args = append(args, q.End)
	}
	if len(q.Kinds) > 0 {
		query += ` AND e.kind IN (?` + strings.Repeat(", ?", len(q.Kinds)-1) + `)`
		for _, k := range q.Kinds {
			args = append(args, k)
		}
	}
	if q.AfterID > 0 {
		if q.Ascending {
			query += ` AND (e.occurred_at > ? OR (e.occurred_at = ? AND e.id > ?))`
		} else {
			query += ` AND (e.occurred_at < ? OR (e.occurred_at = ? AND e.id < ?))`
		}
		args = append(args, q.AfterTS, q.AfterTS, q.AfterID)
	}
	if q.Ascending {
		query += ` ORDER BY e.occurred_at, e.id`
	} else {
		query += ` ORDER BY e.occurred_at DESC, e.id DESC`
	}
	query += ` LIMIT ?`
	args = append(args, q.Limit)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []EventRow
	for rows.Next() {
		var e EventRow
		if err := rows.Scan(&e.ID, &e.Kind, &e.Severity, &e.MessageID, &e.ProviderID,
			&e.Recipient, &e.OccurredAt, &e.EmailID); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func trimID(id string) string {
	return strings.Trim(strings.TrimSpace(id), "<>")
}

func (s *Spool) Suppress(address, reason string) error {
	_, err := s.db.Exec(
		`INSERT OR REPLACE INTO suppressions (address, reason, created_at) VALUES (?, ?, ?)`,
		NormalizeAddress(address), reason, time.Now().UnixNano(),
	)
	return err
}

func (s *Spool) IsSuppressed(address string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM suppressions WHERE address = ?`, NormalizeAddress(address)).Scan(&n)
	return n > 0, err
}

func (s *Spool) Suppressed(addresses []string) (map[string]bool, error) {
	blocked := map[string]bool{}
	const chunk = 500
	for start := 0; start < len(addresses); start += chunk {
		batch := addresses[start:min(start+chunk, len(addresses))]
		query := `SELECT address FROM suppressions WHERE address IN (?` +
			strings.Repeat(", ?", len(batch)-1) + `)`
		args := make([]any, len(batch))
		for i, addr := range batch {
			args[i] = NormalizeAddress(addr)
		}
		rows, err := s.db.Query(query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var addr string
			if err := rows.Scan(&addr); err != nil {
				rows.Close()
				return nil, err
			}
			blocked[addr] = true
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return blocked, nil
}

func NormalizeAddress(address string) string {
	return strings.ToLower(strings.TrimSpace(address))
}
