package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// Store 封装 SQLite 连接。SQLite 写入是串行的，这里把连接池限制为 1，
// 彻底避免 "database is locked"，对这个量级的站点完全够用。
type Store struct {
	DB *sql.DB
}

func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("创建数据目录失败: %w", err)
		}
	}

	dsn := "file:" + path +
		"?_pragma=busy_timeout(5000)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=foreign_keys(1)" +
		"&_pragma=synchronous(NORMAL)"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开数据库失败: %w", err)
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("连接数据库失败: %w", err)
	}

	s := &Store{DB: db}
	if err := s.migrate(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.DB.Close() }

var schema = []string{
	`CREATE TABLE IF NOT EXISTS users (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		email         TEXT NOT NULL UNIQUE,
		password_hash TEXT NOT NULL,
		role          TEXT NOT NULL DEFAULT 'student',
		created_at    INTEGER NOT NULL DEFAULT (strftime('%s','now'))
	)`,

	`CREATE TABLE IF NOT EXISTS courses (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		title       TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		cover       TEXT NOT NULL DEFAULT '',
		sort        INTEGER NOT NULL DEFAULT 0,
		created_at  INTEGER NOT NULL DEFAULT (strftime('%s','now'))
	)`,

	// 阶段：课程下的分组，比如「第一阶段 · 入门」。小节可以不属于任何阶段（stage_id = 0）
	`CREATE TABLE IF NOT EXISTS stages (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		course_id  INTEGER NOT NULL REFERENCES courses(id) ON DELETE CASCADE,
		title      TEXT NOT NULL,
		sort       INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL DEFAULT (strftime('%s','now'))
	)`,

	`CREATE INDEX IF NOT EXISTS idx_stages_course ON stages(course_id, sort)`,

	`CREATE TABLE IF NOT EXISTS lessons (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		course_id    INTEGER NOT NULL REFERENCES courses(id) ON DELETE CASCADE,
		stage_id     INTEGER NOT NULL DEFAULT 0,
		title        TEXT NOT NULL,
		source_name  TEXT NOT NULL DEFAULT '',
		video_file   TEXT NOT NULL DEFAULT '',
		poster_file  TEXT NOT NULL DEFAULT '',
		duration_sec REAL NOT NULL DEFAULT 0,
		size_bytes   INTEGER NOT NULL DEFAULT 0,
		status       TEXT NOT NULL DEFAULT 'pending',
		err_msg      TEXT NOT NULL DEFAULT '',
		sort         INTEGER NOT NULL DEFAULT 0,
		created_at   INTEGER NOT NULL DEFAULT (strftime('%s','now')),
		remote_url   TEXT NOT NULL DEFAULT '',
		bytes_done   INTEGER NOT NULL DEFAULT 0,
		bytes_total  INTEGER NOT NULL DEFAULT 0,
		source_provider  TEXT NOT NULL DEFAULT '',
		source_file_id   TEXT NOT NULL DEFAULT '',
		source_pick_code TEXT NOT NULL DEFAULT ''
	)`,

	`CREATE INDEX IF NOT EXISTS idx_lessons_course ON lessons(course_id, sort)`,
	`CREATE INDEX IF NOT EXISTS idx_lessons_status ON lessons(status)`,

	`CREATE TABLE IF NOT EXISTS progress (
		user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		lesson_id    INTEGER NOT NULL REFERENCES lessons(id) ON DELETE CASCADE,
		position_sec REAL NOT NULL DEFAULT 0,
		duration_sec REAL NOT NULL DEFAULT 0,
		completed    INTEGER NOT NULL DEFAULT 0,
		updated_at   INTEGER NOT NULL DEFAULT (strftime('%s','now')),
		PRIMARY KEY (user_id, lesson_id)
	)`,

	`CREATE TABLE IF NOT EXISTS sessions (
		token      TEXT PRIMARY KEY,
		user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		expires_at INTEGER NOT NULL
	)`,

	// 网盘账号：一个网盘存一条，Cookie 直接落库，仅在管理端使用
	`CREATE TABLE IF NOT EXISTS pan_accounts (
		provider   TEXT PRIMARY KEY,
		cookie     TEXT NOT NULL,
		updated_at INTEGER NOT NULL DEFAULT (strftime('%s','now'))
	)`,
}

func (s *Store) migrate() error {
	for _, stmt := range schema {
		if _, err := s.DB.Exec(stmt); err != nil {
			return fmt.Errorf("初始化表结构失败: %w", err)
		}
	}

	// 老版本数据库升级：lessons 表补上直链导入相关字段
	columns := []struct{ name, def string }{
		{"stage_id", "INTEGER NOT NULL DEFAULT 0"},
		{"remote_url", "TEXT NOT NULL DEFAULT ''"},
		{"bytes_done", "INTEGER NOT NULL DEFAULT 0"},
		{"bytes_total", "INTEGER NOT NULL DEFAULT 0"},
		{"source_provider", "TEXT NOT NULL DEFAULT ''"},
		{"source_file_id", "TEXT NOT NULL DEFAULT ''"},
		{"source_pick_code", "TEXT NOT NULL DEFAULT ''"},
	}
	for _, c := range columns {
		if err := s.ensureColumn("lessons", c.name, c.def); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ensureColumn(table, column, definition string) error {
	rows, err := s.DB.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return fmt.Errorf("读取表结构失败: %w", err)
	}

	exists := false
	for rows.Next() {
		var (
			cid        int
			name, typ  string
			notNull    int
			dfltValue  any
			primaryKey int
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dfltValue, &primaryKey); err != nil {
			rows.Close()
			return err
		}
		if name == column {
			exists = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if exists {
		return nil
	}

	stmt := "ALTER TABLE " + table + " ADD COLUMN " + column + " " + definition
	if _, err := s.DB.Exec(stmt); err != nil {
		return fmt.Errorf("升级字段 %s.%s 失败: %w", table, column, err)
	}
	return nil
}
