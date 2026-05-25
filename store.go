package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const sampleIntervalSeconds = 10

type Store struct {
	db *sql.DB
}

type ProcessRank struct {
	ProcessID   string  `json:"processId"`
	ProcessName string  `json:"processName"`
	AvgCPU      float64 `json:"avgCpu"`
	PeakCPU     float64 `json:"peakCpu"`
	Samples     int     `json:"samples"`
	TotalCPU    float64 `json:"totalCpu"`
}

type TimelinePoint struct {
	Timestamp time.Time `json:"timestamp"`
	AvgCPU    float64   `json:"avgCpu"`
}

type TimelineSeries struct {
	ProcessID   string          `json:"processId"`
	ProcessName string          `json:"processName"`
	Points      []TimelinePoint `json:"points"`
}

func defaultDBPath() (string, error) {
	dir := os.Getenv("XDG_DATA_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dir, "top_cpu", "top_cpu.db"), nil
}

func commandID(command string) string {
	sum := sha256.Sum256([]byte(command))
	return hex.EncodeToString(sum[:])
}

func OpenStore(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(`
		PRAGMA journal_mode = WAL;
		PRAGMA busy_timeout = 5000;
	`); err != nil {
		db.Close()
		return nil, err
	}
	if err := migrateLegacyStore(db); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS commands (
			id          TEXT PRIMARY KEY,
			command     TEXT NOT NULL UNIQUE,
			first_seen  INTEGER NOT NULL,
			last_seen   INTEGER NOT NULL
		);

		CREATE TABLE IF NOT EXISTS cpu_samples (
			recorded_at INTEGER NOT NULL,
			command_id  TEXT NOT NULL,
			pid         TEXT NOT NULL,
			cpu_pct     REAL NOT NULL,
			FOREIGN KEY(command_id) REFERENCES commands(id)
		);

		CREATE INDEX IF NOT EXISTS idx_cpu_samples_time ON cpu_samples(recorded_at);
		CREATE INDEX IF NOT EXISTS idx_cpu_samples_command_time ON cpu_samples(command_id, recorded_at);
		CREATE INDEX IF NOT EXISTS idx_commands_last_seen ON commands(last_seen);
	`); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func migrateLegacyStore(db *sql.DB) error {
	hasSamples, err := tableExists(db, "cpu_samples")
	if err != nil || !hasSamples {
		return err
	}
	hasCommandID, err := columnExists(db, "cpu_samples", "command_id")
	if err != nil || hasCommandID {
		return err
	}
	hasProcessName, err := columnExists(db, "cpu_samples", "process_name")
	if err != nil || !hasProcessName {
		return err
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`
		CREATE TABLE IF NOT EXISTS commands (
			id          TEXT PRIMARY KEY,
			command     TEXT NOT NULL UNIQUE,
			first_seen  INTEGER NOT NULL,
			last_seen   INTEGER NOT NULL
		);
		CREATE TABLE cpu_samples_new (
			recorded_at INTEGER NOT NULL,
			command_id  TEXT NOT NULL,
			pid         TEXT NOT NULL,
			cpu_pct     REAL NOT NULL,
			FOREIGN KEY(command_id) REFERENCES commands(id)
		);
	`); err != nil {
		return err
	}

	rows, err := tx.Query(`SELECT process_name, cpu_pct, recorded_at FROM cpu_samples`)
	if err != nil {
		return err
	}
	defer rows.Close()

	cmdStmt, err := tx.Prepare(`
		INSERT INTO commands (id, command, first_seen, last_seen)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			first_seen = MIN(first_seen, excluded.first_seen),
			last_seen = MAX(last_seen, excluded.last_seen)
	`)
	if err != nil {
		return err
	}
	defer cmdStmt.Close()

	sampleStmt, err := tx.Prepare(`
		INSERT INTO cpu_samples_new (recorded_at, command_id, pid, cpu_pct)
		VALUES (?, ?, '', ?)
	`)
	if err != nil {
		return err
	}
	defer sampleStmt.Close()

	for rows.Next() {
		var command string
		var cpu float64
		var recordedAt int64
		if err := rows.Scan(&command, &cpu, &recordedAt); err != nil {
			return err
		}
		command = processNameWithoutPID(command)
		id := commandID(command)
		if _, err := cmdStmt.Exec(id, command, recordedAt, recordedAt); err != nil {
			return err
		}
		if _, err := sampleStmt.Exec(recordedAt, id, cpu); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		DROP TABLE cpu_samples;
		ALTER TABLE cpu_samples_new RENAME TO cpu_samples;
	`); err != nil {
		return err
	}
	return tx.Commit()
}

func tableExists(db *sql.DB, name string) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&n)
	return n > 0, err
}

func columnExists(db *sql.DB, table, column string) (bool, error) {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var defaultValue any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &defaultValue, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) Insert(entries []rawEntry, at time.Time) error {
	if len(entries) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	cmdStmt, err := tx.Prepare(`
		INSERT INTO commands (id, command, first_seen, last_seen)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET last_seen = excluded.last_seen
	`)
	if err != nil {
		return err
	}
	defer cmdStmt.Close()

	sampleStmt, err := tx.Prepare(`
		INSERT INTO cpu_samples (recorded_at, command_id, pid, cpu_pct)
		VALUES (?, ?, ?, ?)
	`)
	if err != nil {
		return err
	}
	defer sampleStmt.Close()

	ts := at.Unix()
	for _, e := range entries {
		processName := strings.TrimSpace(processNameWithoutPID(e.name))
		if processName == "" {
			processName = strings.TrimSpace(e.command)
		}
		if processName == "" {
			processName = "unknown"
		}
		id := commandID(processName)
		if _, err := cmdStmt.Exec(id, processName, ts, ts); err != nil {
			return err
		}
		if _, err := sampleStmt.Exec(ts, id, e.pid, e.cpu); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) Purge(before time.Time) error {
	_, err := s.db.Exec(`DELETE FROM cpu_samples WHERE recorded_at < ?`, before.Unix())
	return err
}

func (s *Store) QueryProcesses(start, end time.Time, q string, limit int, excluded map[string]struct{}) ([]ProcessRank, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if !end.After(start) {
		return []ProcessRank{}, nil
	}
	args := []any{start.Unix(), end.Unix(), sampleIntervalSeconds}
	filter := ""
	if strings.TrimSpace(q) != "" {
		filter = " AND lower(c.command) LIKE ?"
		args = append(args, "%"+strings.ToLower(strings.TrimSpace(q))+"%")
	}
	exclusionFilter, exclusionArgs := excludedSQL("c.command", excluded)
	filter += exclusionFilter
	args = append(args, exclusionArgs...)
	args = append(args, limit)

	rows, err := s.db.Query(`
		WITH command_snapshots AS (
			SELECT command_id, recorded_at, SUM(cpu_pct) AS cpu_pct
			FROM cpu_samples
			WHERE recorded_at >= ? AND recorded_at < ?
			GROUP BY command_id, recorded_at
		)
		SELECT c.id, c.command, AVG(s.cpu_pct), MAX(s.cpu_pct), COUNT(*), SUM(s.cpu_pct) * ?
		FROM command_snapshots s
		JOIN commands c ON c.id = s.command_id
		WHERE 1 = 1`+filter+`
		GROUP BY c.id, c.command
		ORDER BY SUM(s.cpu_pct) DESC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ProcessRank
	for rows.Next() {
		var p ProcessRank
		if err := rows.Scan(&p.ProcessID, &p.ProcessName, &p.AvgCPU, &p.PeakCPU, &p.Samples, &p.TotalCPU); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) TopCommandIDs(start, end time.Time, limit int, excluded map[string]struct{}) ([]string, error) {
	if limit <= 0 {
		limit = 10
	}
	exclusionFilter, exclusionArgs := excludedSQL("c.command", excluded)
	args := []any{start.Unix(), end.Unix()}
	args = append(args, exclusionArgs...)
	args = append(args, limit)
	rows, err := s.db.Query(`
		SELECT s.command_id
		FROM cpu_samples s
		JOIN commands c ON c.id = s.command_id
		WHERE s.recorded_at >= ? AND s.recorded_at < ?`+exclusionFilter+`
		GROUP BY s.command_id
		ORDER BY SUM(cpu_pct) DESC
		LIMIT ?
	`, args...)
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

func (s *Store) QueryTimeline(start, end time.Time, commandIDs []string, limit, buckets int, excluded map[string]struct{}) ([]TimelineSeries, error) {
	if !end.After(start) {
		return []TimelineSeries{}, nil
	}
	if buckets <= 0 {
		buckets = 168
	}
	if buckets > 1000 {
		buckets = 1000
	}
	if len(commandIDs) == 0 {
		ids, err := s.TopCommandIDs(start, end, limit, excluded)
		if err != nil {
			return nil, err
		}
		commandIDs = ids
	}
	if len(commandIDs) == 0 {
		return []TimelineSeries{}, nil
	}

	span := end.Unix() - start.Unix()
	if span < int64(buckets) {
		buckets = int(span)
		if buckets < 1 {
			buckets = 1
		}
	}
	bucketWidth := (span + int64(buckets) - 1) / int64(buckets)
	if bucketWidth < 1 {
		bucketWidth = 1
	}

	out := make([]TimelineSeries, 0, len(commandIDs))
	for _, id := range commandIDs {
		series, err := s.queryCommandTimeline(start.Unix(), bucketWidth, buckets, id, excluded)
		if err != nil {
			return nil, err
		}
		if series.ProcessID != "" {
			out = append(out, series)
		}
	}
	return out, nil
}

func (s *Store) queryCommandTimeline(startUnix, bucketWidth int64, buckets int, commandID string, excluded map[string]struct{}) (TimelineSeries, error) {
	var command string
	if err := s.db.QueryRow(`SELECT command FROM commands WHERE id = ?`, commandID).Scan(&command); err != nil {
		if err == sql.ErrNoRows {
			return TimelineSeries{}, nil
		}
		return TimelineSeries{}, err
	}
	if isNameExcluded(command, excluded) {
		return TimelineSeries{}, nil
	}

	points := make([]TimelinePoint, buckets)
	for i := range points {
		points[i] = TimelinePoint{Timestamp: time.Unix(startUnix+int64(i)*bucketWidth, 0)}
	}

	rows, err := s.db.Query(`
		WITH command_snapshots AS (
			SELECT recorded_at, SUM(cpu_pct) AS cpu_pct
			FROM cpu_samples
			WHERE command_id = ?
			  AND recorded_at >= ?
			  AND recorded_at < ?
			GROUP BY recorded_at
		)
		SELECT ((recorded_at - ?) / ?) AS bucket_idx, AVG(cpu_pct)
		FROM command_snapshots
		GROUP BY bucket_idx
		ORDER BY bucket_idx
	`, commandID, startUnix, startUnix+int64(buckets)*bucketWidth, startUnix, bucketWidth)
	if err != nil {
		return TimelineSeries{}, err
	}
	defer rows.Close()

	for rows.Next() {
		var idx int
		var avg float64
		if err := rows.Scan(&idx, &avg); err != nil {
			return TimelineSeries{}, err
		}
		if idx >= 0 && idx < len(points) {
			points[idx].AvgCPU = avg
		}
	}
	if err := rows.Err(); err != nil {
		return TimelineSeries{}, err
	}
	return TimelineSeries{ProcessID: commandID, ProcessName: command, Points: points}, nil
}

func isNameExcluded(name string, excluded map[string]struct{}) bool {
	if len(excluded) == 0 {
		return false
	}
	_, ok := excluded[processNameWithoutPID(name)]
	return ok
}

func excludedSQL(column string, excluded map[string]struct{}) (string, []any) {
	if len(excluded) == 0 {
		return "", nil
	}
	names := make([]string, 0, len(excluded))
	for name := range excluded {
		name = strings.TrimSpace(name)
		if name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "", nil
	}
	placeholders := make([]string, len(names))
	args := make([]any, len(names))
	for i, name := range names {
		placeholders[i] = "?"
		args[i] = name
	}
	return " AND " + column + " NOT IN (" + strings.Join(placeholders, ",") + ")", args
}

func dbExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func formatDBPath(p string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	if rel, err := filepath.Rel(home, p); err == nil && len(rel) > 0 && rel[0] != '.' {
		return "~/" + rel
	}
	return p
}
