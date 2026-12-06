package batch

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const (
	StatusPending       = "pending"
	StatusInProgress    = "in_progress"
	StatusDone          = "done"
	StatusPartialFailed = "partial_failed"
	StatusFailed        = "failed"
	StatusSkipped       = "skipped"

	DefaultProgressDBName  = "batch-progress.db"
	DefaultProgressLogName = "batch-progress.log"
)

// CourseRecord represents a row in course_progress.
type CourseRecord struct {
	CourseKey  string
	Raw        string
	Kind       string
	CourseID   int
	Title      string
	IsVideo    bool
	Status     string
	OutputMask int
	Quality    string
	EPUBStatus string
	Error      string
	UpdatedAt  string
}

// ResourceRecord represents a row in resource_progress.
type ResourceRecord struct {
	CourseKey    string
	ArticleID    int
	Resource     string
	ArticleTitle string
	Status       string
	Error        string
	UpdatedAt    string
}

// ProgressStore persists batch download progress in SQLite and appends
// human-readable events to a companion log file.
type ProgressStore struct {
	mu      sync.Mutex
	db      *sql.DB
	logFile *os.File
	dbPath  string
	logPath string
}

// OpenProgressStore opens (or creates) the SQLite progress DB at dbPath and
// opens a companion append-only log file in the same directory.
func OpenProgressStore(dbPath string) (*ProgressStore, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), os.ModePerm); err != nil {
		return nil, fmt.Errorf("创建进度目录失败: %w", err)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("打开 SQLite 进度库失败: %w", err)
	}
	// Single writer connection prevents SQLITE_BUSY under concurrent callbacks.
	db.SetMaxOpenConns(1)

	if err := initProgressSchema(db); err != nil {
		_ = db.Close()
		return nil, err
	}

	logPath := filepath.Join(filepath.Dir(dbPath), DefaultProgressLogName)
	lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("打开进度日志文件失败: %w", err)
	}

	return &ProgressStore{
		db:      db,
		logFile: lf,
		dbPath:  dbPath,
		logPath: logPath,
	}, nil
}

func initProgressSchema(db *sql.DB) error {
	stmts := []string{
		`PRAGMA journal_mode=WAL;`,
		`PRAGMA busy_timeout=5000;`,
		`CREATE TABLE IF NOT EXISTS course_progress (
			course_key  TEXT PRIMARY KEY,
			raw         TEXT NOT NULL,
			kind        TEXT NOT NULL,
			course_id   INTEGER NOT NULL,
			title       TEXT NOT NULL DEFAULT '',
			is_video    INTEGER NOT NULL DEFAULT 0,
			status      TEXT NOT NULL DEFAULT 'pending',
			output_mask INTEGER NOT NULL DEFAULT 0,
			quality     TEXT NOT NULL DEFAULT '',
			epub_status TEXT NOT NULL DEFAULT '',
			error       TEXT NOT NULL DEFAULT '',
			updated_at  TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS resource_progress (
			course_key    TEXT NOT NULL,
			article_id    INTEGER NOT NULL,
			resource      TEXT NOT NULL,
			article_title TEXT NOT NULL DEFAULT '',
			status        TEXT NOT NULL,
			error         TEXT NOT NULL DEFAULT '',
			updated_at    TEXT NOT NULL,
			PRIMARY KEY (course_key, article_id, resource)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_resource_progress_status ON resource_progress(course_key, status);`,
		`CREATE TABLE IF NOT EXISTS progress_events (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			created_at TEXT NOT NULL,
			event_type TEXT NOT NULL,
			course_key TEXT NOT NULL DEFAULT '',
			article_id INTEGER NOT NULL DEFAULT 0,
			resource   TEXT NOT NULL DEFAULT '',
			title      TEXT NOT NULL DEFAULT '',
			error      TEXT NOT NULL DEFAULT ''
		);`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("初始化 SQLite 进度表失败: %w", err)
		}
	}
	return nil
}

// DBPath returns the SQLite database path.
func (s *ProgressStore) DBPath() string {
	return s.dbPath
}

// LogPath returns the companion text log path.
func (s *ProgressStore) LogPath() string {
	return s.logPath
}

// Close closes both the log file and SQLite database.
func (s *ProgressStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var firstErr error
	if s.logFile != nil {
		if err := s.logFile.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		s.logFile = nil
	}
	if s.db != nil {
		if err := s.db.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		s.db = nil
	}
	return firstErr
}

// GetCourse fetches the stored progress record for a course key, or (nil, nil) if not found.
func (s *ProgressStore) GetCourse(courseKey string) (*CourseRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	row := s.db.QueryRow(`
		SELECT course_key, raw, kind, course_id, title, is_video, status, output_mask, quality, epub_status, error, updated_at
		FROM course_progress WHERE course_key = ?`, courseKey)

	var rec CourseRecord
	var isVideo int
	err := row.Scan(
		&rec.CourseKey, &rec.Raw, &rec.Kind, &rec.CourseID, &rec.Title,
		&isVideo, &rec.Status, &rec.OutputMask, &rec.Quality, &rec.EPUBStatus, &rec.Error, &rec.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.IsVideo = isVideo != 0
	return &rec, nil
}

// ShouldSkipCourse reports whether the course is already fully completed for the requested outputs/quality.
func (s *ProgressStore) ShouldSkipCourse(courseKey string, wantOutputMask int, wantQuality string) (bool, *CourseRecord, error) {
	rec, err := s.GetCourse(courseKey)
	if err != nil || rec == nil {
		return false, rec, err
	}
	if rec.Status != StatusDone {
		return false, rec, nil
	}
	if rec.IsVideo {
		if wantQuality == "" || rec.Quality == wantQuality {
			return true, rec, nil
		}
		return false, rec, nil
	}
	if (rec.OutputMask & wantOutputMask) == wantOutputMask {
		return true, rec, nil
	}
	return false, rec, nil
}

// ShouldRunInRetryFailedMode returns true if the course has not yet succeeded.
func (s *ProgressStore) ShouldRunInRetryFailedMode(courseKey string) (bool, error) {
	rec, err := s.GetCourse(courseKey)
	if err != nil {
		return false, err
	}
	if rec == nil {
		return true, nil
	}
	return rec.Status != StatusDone, nil
}

// UpsertCourse inserts or updates a course progress record.
func (s *ProgressStore) UpsertCourse(rec CourseRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if rec.UpdatedAt == "" {
		rec.UpdatedAt = nowRFC3339()
	}
	isVideo := 0
	if rec.IsVideo {
		isVideo = 1
	}

	_, err := s.db.Exec(`
		INSERT INTO course_progress (course_key, raw, kind, course_id, title, is_video, status, output_mask, quality, epub_status, error, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(course_key) DO UPDATE SET
			raw = excluded.raw,
			kind = excluded.kind,
			course_id = excluded.course_id,
			title = CASE WHEN excluded.title != '' THEN excluded.title ELSE course_progress.title END,
			is_video = excluded.is_video,
			status = excluded.status,
			output_mask = CASE
				WHEN excluded.status = 'done' THEN (course_progress.output_mask | excluded.output_mask)
				ELSE excluded.output_mask
			END,
			quality = CASE WHEN excluded.quality != '' THEN excluded.quality ELSE course_progress.quality END,
			epub_status = CASE WHEN excluded.epub_status != '' THEN excluded.epub_status ELSE course_progress.epub_status END,
			error = excluded.error,
			updated_at = excluded.updated_at`,
		rec.CourseKey, rec.Raw, rec.Kind, rec.CourseID, rec.Title,
		isVideo, rec.Status, rec.OutputMask, rec.Quality, rec.EPUBStatus, rec.Error, rec.UpdatedAt,
	)
	return err
}

// RecordResource upserts a single article/resource outcome and writes an event entry.
func (s *ProgressStore) RecordResource(courseKey string, articleID int, articleTitle, resource, status, errMsg string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	ts := nowRFC3339()
	_, err := s.db.Exec(`
		INSERT INTO resource_progress (course_key, article_id, resource, article_title, status, error, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(course_key, article_id, resource) DO UPDATE SET
			article_title = excluded.article_title,
			status = excluded.status,
			error = excluded.error,
			updated_at = excluded.updated_at`,
		courseKey, articleID, resource, articleTitle, status, errMsg, ts,
	)
	if err != nil {
		return err
	}

	eventType := "RES_OK"
	switch status {
	case StatusFailed:
		eventType = "RES_FAIL"
	case StatusSkipped:
		eventType = "RES_SKIP"
	}
	return s.recordEventLocked(ts, eventType, courseKey, articleID, resource, articleTitle, errMsg)
}

// RecordEvent writes a course-level or batch-level event to both SQLite and the text log.
func (s *ProgressStore) RecordEvent(eventType, courseKey string, articleID int, resource, title, errMsg string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recordEventLocked(nowRFC3339(), eventType, courseKey, articleID, resource, title, errMsg)
}

func (s *ProgressStore) recordEventLocked(ts, eventType, courseKey string, articleID int, resource, title, errMsg string) error {
	_, err := s.db.Exec(`
		INSERT INTO progress_events (created_at, event_type, course_key, article_id, resource, title, error)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		ts, eventType, courseKey, articleID, resource, title, errMsg,
	)
	if err != nil {
		return err
	}

	if s.logFile != nil {
		var parts []string
		parts = append(parts, ts, fmt.Sprintf("[%-12s]", eventType))
		if courseKey != "" {
			parts = append(parts, courseKey)
		}
		if articleID > 0 {
			parts = append(parts, fmt.Sprintf("aid=%d", articleID))
		}
		if resource != "" {
			parts = append(parts, fmt.Sprintf("res=%s", resource))
		}
		if title != "" {
			parts = append(parts, fmt.Sprintf("%q", title))
		}
		if errMsg != "" {
			parts = append(parts, fmt.Sprintf("err=%q", errMsg))
		}
		_, _ = fmt.Fprintln(s.logFile, strings.Join(parts, " "))
	}
	return nil
}

// ListFailedResources returns all resources currently in failed status for a course.
func (s *ProgressStore) ListFailedResources(courseKey string) ([]ResourceRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(`
		SELECT course_key, article_id, resource, article_title, status, error, updated_at
		FROM resource_progress
		WHERE course_key = ? AND status = ?
		ORDER BY article_id, resource`, courseKey, StatusFailed)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = rows.Close()
	}()

	var list []ResourceRecord
	for rows.Next() {
		var r ResourceRecord
		if err := rows.Scan(&r.CourseKey, &r.ArticleID, &r.Resource, &r.ArticleTitle, &r.Status, &r.Error, &r.UpdatedAt); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

func nowRFC3339() string {
	return time.Now().Format(time.RFC3339)
}
