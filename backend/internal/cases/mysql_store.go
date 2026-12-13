package cases

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

// NewMySQLStore uses MySQL for case, message, assessment, evidence, and report metadata.
// Original uploaded files remain in the private dataDir/uploads directory.
// The current store runs as a single backend instance; multiple writers require
// a SQL-first repository rather than the in-memory cache used here.
func NewMySQLStore(dsn, dataDir string) (*Store, error) {
	if dsn == "" || dataDir == "" {
		return nil, errors.New("mysql DSN and data directory are required")
	}
	store, _ := NewStore("")
	store.uploadDir = filepath.Join(dataDir, "uploads")
	if err := os.MkdirAll(store.uploadDir, 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(5)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(5 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connect to MySQL: %w", err)
	}
	store.db = db
	if err := store.initMySQL(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := store.loadMySQL(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

func (s *Store) initMySQL(ctx context.Context) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS shield_cases (
			id VARCHAR(64) PRIMARY KEY,
			owner_id CHAR(64) NOT NULL,
			payload JSON NOT NULL,
			updated_at DATETIME(6) NOT NULL,
			INDEX idx_owner_updated (owner_id, updated_at)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS shield_messages (
			id VARCHAR(64) PRIMARY KEY,
			case_id VARCHAR(64) NOT NULL,
			payload JSON NOT NULL,
			FOREIGN KEY (case_id) REFERENCES shield_cases(id) ON DELETE CASCADE,
			INDEX idx_case_id (case_id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS shield_assessments (
			id VARCHAR(64) PRIMARY KEY,
			case_id VARCHAR(64) NOT NULL,
			payload JSON NOT NULL,
			FOREIGN KEY (case_id) REFERENCES shield_cases(id) ON DELETE CASCADE,
			INDEX idx_case_id (case_id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS shield_evidence (
			id VARCHAR(64) PRIMARY KEY,
			case_id VARCHAR(64) NOT NULL,
			payload JSON NOT NULL,
			FOREIGN KEY (case_id) REFERENCES shield_cases(id) ON DELETE CASCADE,
			INDEX idx_case_id (case_id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS shield_reports (
			id VARCHAR(64) PRIMARY KEY,
			case_id VARCHAR(64) NOT NULL,
			version INT NOT NULL,
			payload JSON NOT NULL,
			FOREIGN KEY (case_id) REFERENCES shield_cases(id) ON DELETE CASCADE,
			UNIQUE KEY uniq_case_version (case_id, version)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	}
	for _, statement := range statements {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("initialize MySQL tables: %w", err)
		}
	}
	return nil
}

func (s *Store) loadMySQL(ctx context.Context) error {
	caseRows, err := s.db.QueryContext(ctx, `SELECT id, owner_id, payload FROM shield_cases`)
	if err != nil {
		return err
	}
	for caseRows.Next() {
		var id, owner string
		var payload []byte
		if err := caseRows.Scan(&id, &owner, &payload); err != nil {
			_ = caseRows.Close()
			return err
		}
		var item Case
		if err := json.Unmarshal(payload, &item); err != nil {
			_ = caseRows.Close()
			return err
		}
		if item.ID != id {
			_ = caseRows.Close()
			return fmt.Errorf("case metadata mismatch: %s", id)
		}
		s.data.Cases[id] = item
		s.data.Owners[id] = owner
	}
	if err := caseRows.Err(); err != nil {
		_ = caseRows.Close()
		return err
	}
	_ = caseRows.Close()

	if err := loadMySQLItems(ctx, s.db, `SELECT case_id, payload FROM shield_messages`, func(caseID string, payload []byte) error {
		var item Message
		if err := json.Unmarshal(payload, &item); err != nil {
			return err
		}
		if item.CaseID != caseID {
			return errors.New("message case mismatch")
		}
		s.data.Messages[caseID] = append(s.data.Messages[caseID], item)
		return nil
	}); err != nil {
		return err
	}
	if err := loadMySQLItems(ctx, s.db, `SELECT case_id, payload FROM shield_assessments`, func(caseID string, payload []byte) error {
		var item Assessment
		if err := json.Unmarshal(payload, &item); err != nil {
			return err
		}
		if item.CaseID != caseID {
			return errors.New("assessment case mismatch")
		}
		s.data.Assessments[caseID] = append(s.data.Assessments[caseID], item)
		return nil
	}); err != nil {
		return err
	}
	if err := loadMySQLItems(ctx, s.db, `SELECT case_id, payload FROM shield_evidence`, func(caseID string, payload []byte) error {
		var item Evidence
		if err := json.Unmarshal(payload, &item); err != nil {
			return err
		}
		if item.CaseID != caseID {
			return errors.New("evidence case mismatch")
		}
		s.data.Evidence[caseID] = append(s.data.Evidence[caseID], item)
		return nil
	}); err != nil {
		return err
	}
	if err := loadMySQLItems(ctx, s.db, `SELECT case_id, payload FROM shield_reports`, func(caseID string, payload []byte) error {
		var item Report
		if err := json.Unmarshal(payload, &item); err != nil {
			return err
		}
		if item.CaseID != caseID {
			return errors.New("report case mismatch")
		}
		s.data.Reports[caseID] = append(s.data.Reports[caseID], item)
		return nil
	}); err != nil {
		return err
	}
	for caseID := range s.data.Cases {
		sort.SliceStable(s.data.Messages[caseID], func(i, j int) bool {
			return s.data.Messages[caseID][i].CreatedAt.Before(s.data.Messages[caseID][j].CreatedAt)
		})
		sort.SliceStable(s.data.Assessments[caseID], func(i, j int) bool {
			return s.data.Assessments[caseID][i].CreatedAt.Before(s.data.Assessments[caseID][j].CreatedAt)
		})
		sort.SliceStable(s.data.Evidence[caseID], func(i, j int) bool {
			return s.data.Evidence[caseID][i].CreatedAt.Before(s.data.Evidence[caseID][j].CreatedAt)
		})
		sort.SliceStable(s.data.Reports[caseID], func(i, j int) bool {
			return s.data.Reports[caseID][i].Version < s.data.Reports[caseID][j].Version
		})
	}
	return nil
}

func loadMySQLItems(ctx context.Context, db *sql.DB, query string, appendItem func(string, []byte) error) error {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var caseID string
		var payload []byte
		if err := rows.Scan(&caseID, &payload); err != nil {
			return err
		}
		if err := appendItem(caseID, payload); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *Store) persistMySQLCaseLocked(caseID string) error {
	item, ok := s.data.Cases[caseID]
	if !ok {
		return ErrNotFound
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	payload, err := json.Marshal(item)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO shield_cases (id, owner_id, payload, updated_at) VALUES (?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE owner_id=VALUES(owner_id), payload=VALUES(payload), updated_at=VALUES(updated_at)`,
		caseID, s.data.Owners[caseID], payload, item.UpdatedAt.UTC()); err != nil {
		return err
	}
	for _, message := range s.data.Messages[caseID] {
		payload, err := json.Marshal(message)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO shield_messages (id, case_id, payload) VALUES (?, ?, ?)
			ON DUPLICATE KEY UPDATE payload=VALUES(payload)`, message.ID, caseID, payload); err != nil {
			return err
		}
	}
	for _, assessment := range s.data.Assessments[caseID] {
		payload, err := json.Marshal(assessment)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO shield_assessments (id, case_id, payload) VALUES (?, ?, ?)
			ON DUPLICATE KEY UPDATE payload=VALUES(payload)`, assessment.ID, caseID, payload); err != nil {
			return err
		}
	}
	for _, evidence := range s.data.Evidence[caseID] {
		payload, err := json.Marshal(evidence)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO shield_evidence (id, case_id, payload) VALUES (?, ?, ?)
			ON DUPLICATE KEY UPDATE payload=VALUES(payload)`, evidence.ID, caseID, payload); err != nil {
			return err
		}
	}
	for _, report := range s.data.Reports[caseID] {
		payload, err := json.Marshal(report)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO shield_reports (id, case_id, version, payload) VALUES (?, ?, ?, ?)
			ON DUPLICATE KEY UPDATE payload=VALUES(payload)`, report.ID, caseID, report.Version, payload); err != nil {
			return err
		}
	}
	return tx.Commit()
}
