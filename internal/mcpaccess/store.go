// Package mcpaccess owns the independent MCP credential and request database.
package mcpaccess

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Limits struct{ RPM, Concurrent, Global, Seconds, Days int }
type Store struct {
	db      *sql.DB
	limits  Limits
	mu      sync.Mutex
	users   map[string]*counter
	running int
}
type counter struct {
	minute           int64
	requests, active int
}
type Identity struct {
	User, Key       string
	RPM, Concurrent int
}

func Open(dir string, l Limits) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "mcp.db"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA busy_timeout=5000;
 PRAGMA journal_mode=WAL;
 CREATE TABLE IF NOT EXISTS users(name TEXT PRIMARY KEY, enabled INTEGER DEFAULT 1,rpm INTEGER,concurrent INTEGER);
 CREATE TABLE IF NOT EXISTS keys(id TEXT PRIMARY KEY,user TEXT NOT NULL,name TEXT,hash BLOB UNIQUE,revoked INTEGER DEFAULT 0);
 CREATE TABLE IF NOT EXISTS calls(id TEXT PRIMARY KEY,user TEXT,key_id TEXT,tool TEXT,symbol TEXT,interval TEXT,range_from TEXT,range_to TEXT,started INTEGER,ended INTEGER,status TEXT,reason TEXT,duration_ms INTEGER,rows INTEGER,response_bytes INTEGER,source TEXT,concurrency INTEGER);
 CREATE INDEX IF NOT EXISTS by_time ON calls(started);
 CREATE INDEX IF NOT EXISTS by_user ON calls(user,started);
 CREATE INDEX IF NOT EXISTS running ON calls(status) WHERE status='active';`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, limits: l, users: map[string]*counter{}}, nil
}
func (s *Store) Close() error { return s.db.Close() }

// Start is called only by the single serving process, never by admin commands.
func (s *Store) Start(ctx context.Context) error {
	if _, err := s.db.Exec("UPDATE calls SET status='interrupted',reason='restart' WHERE status='active'"); err != nil {
		return err
	}
	prune := func() {
		if _, err := s.db.Exec("DELETE FROM calls WHERE started<? AND status!='active'", time.Now().AddDate(0, 0, -s.limits.Days).UnixMilli()); err != nil {
			slog.Error("MCP retention failed", "error", err)
		}
	}
	prune()
	go func() {
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				prune()
			}
		}
	}()
	return nil
}

var validName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$")

func random(n int) string { b := make([]byte, n); rand.Read(b); return hex.EncodeToString(b) }
func (s *Store) Change(action, user, id string, rpm, concurrent int) error {
	if action != "key revoke" && !validName.MatchString(user) {
		return errors.New("invalid MCP user name")
	}
	var result sql.Result
	var err error
	switch action {
	case "user create":
		result, err = s.db.Exec("INSERT INTO users(name) VALUES(?)", user)
	case "user enable", "user disable":
		result, err = s.db.Exec("UPDATE users SET enabled=? WHERE name=?", action == "user enable", user)
	case "quota set":
		if rpm < 1 || concurrent < 1 {
			return errors.New("positive --rpm and --concurrent required")
		}
		result, err = s.db.Exec("UPDATE users SET rpm=?,concurrent=? WHERE name=?", rpm, concurrent, user)
	case "quota clear":
		result, err = s.db.Exec("UPDATE users SET rpm=NULL,concurrent=NULL WHERE name=?", user)
	case "key revoke":
		result, err = s.db.Exec("UPDATE keys SET revoked=1 WHERE id=?", id)
	default:
		return fmt.Errorf("unknown MCP action %q", action)
	}
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return errors.New("unknown MCP user or key")
	}
	return nil
}
func (s *Store) CreateKey(user, name string) (string, error) {
	if !validName.MatchString(name) {
		return "", errors.New("invalid key name")
	}
	id := random(10)
	token := "mcp_" + id + "." + random(32)
	hash := sha256.Sum256([]byte(token))
	res, err := s.db.Exec("INSERT INTO keys(id,user,name,hash) SELECT ?,name,?,? FROM users WHERE name=? AND enabled=1", id, name, hash[:], user)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return "", errors.New("unknown or disabled MCP user")
	}
	return token, nil
}
func (s *Store) Authenticate(ctx context.Context, token string) (Identity, error) {
	var p Identity
	if !strings.HasPrefix(token, "mcp_") || len(token) != 89 {
		return p, sql.ErrNoRows
	}
	hash := sha256.Sum256([]byte(token))
	err := s.db.QueryRowContext(ctx, `SELECT u.name,k.id,coalesce(u.rpm,?),coalesce(u.concurrent,?) FROM keys k JOIN users u ON u.name=k.user WHERE k.hash=? AND k.revoked=0 AND u.enabled=1`, s.limits.RPM, s.limits.Concurrent, hash[:]).Scan(&p.User, &p.Key, &p.RPM, &p.Concurrent)
	return p, err
}
