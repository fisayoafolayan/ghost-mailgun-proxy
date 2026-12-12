package spool

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
);`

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
	return &Spool{db: db}, nil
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

func (s *Spool) Remove(id string) error {
	_, err := s.db.Exec(`DELETE FROM batches WHERE id = ?`, id)
	return err
}
