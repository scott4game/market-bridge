package mcpaccess

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/scott4game/market-bridge/internal/market"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

type envelope struct {
	Method string
	Params struct {
		Name      string
		Arguments struct {
			Symbol, Underlying, Contract, Interval, From, To string
			Symbols                                          []string
		}
	}
}

func (s *Store) admit(p Identity, tool bool) (int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.users[p.User]
	if c == nil {
		c = &counter{}
		s.users[p.User] = c
	}
	minute := time.Now().Unix() / 60
	if minute != c.minute {
		c.minute = minute
		c.requests = 0
	}
	if c.requests >= p.RPM {
		return 0, "rpm"
	}
	c.requests++
	if !tool {
		return 0, ""
	}
	if c.active >= p.Concurrent {
		return 0, "user_concurrency"
	}
	if s.running >= s.limits.Global {
		return 0, "global_concurrency"
	}
	s.running++
	c.active++
	return c.active, ""
}
func (s *Store) release(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users[user].active--
	s.running--
}

func tooLarge(e envelope) bool {
	a := e.Params.Arguments
	if e.Method != "tools/call" || (e.Params.Name != "get_bars" && e.Params.Name != "get_option_bars") {
		return false
	}
	parse := func(v string) time.Time {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			t, _ = time.Parse(time.DateOnly, v)
		}
		return t
	}
	interval := a.Interval
	if e.Params.Name == "get_option_bars" {
		interval = "1d"
	}
	d := market.IntervalDuration(interval)
	span := parse(a.To).Sub(parse(a.From))
	return span > 0 && (span-1)/d >= 100000
}

type response struct {
	http.ResponseWriter
	code, size, rows int
	source           string
	failed           bool
}

func (w *response) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *response) WriteHeader(code int)        { w.code = code; w.ResponseWriter.WriteHeader(code) }
func (w *response) Write(b []byte) (int, error) {
	var msg struct {
		Error  json.RawMessage
		Result struct {
			IsError           bool
			StructuredContent struct {
				Source       string
				Count        int
				News, Trades []json.RawMessage
			}
		}
	}
	if json.Unmarshal(b, &msg) == nil {
		data := msg.Result.StructuredContent
		w.rows = max(data.Count, len(data.News), len(data.Trades))
		w.source = data.Source
		w.failed = msg.Result.IsError || len(msg.Error) > 0
	}
	n, err := w.ResponseWriter.Write(b)
	w.size += n
	if err != nil {
		w.failed = true
	}
	return n, err
}

func (s *Store) Handler(next http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Values("Authorization")
		if len(auth) != 1 || !strings.HasPrefix(auth[0], "Bearer ") {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		p, err := s.Authenticate(r.Context(), strings.TrimPrefix(auth[0], "Bearer "))
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method != "POST" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			http.Error(w, "invalid request body", http.StatusRequestEntityTooLarge)
			return
		}
		var e envelope
		if json.Unmarshal(b, &e) != nil || e.Method == "" {
			http.Error(w, "invalid MCP request", http.StatusBadRequest)
			return
		}
		tool := e.Method == "tools/call"
		concurrency, reason := s.admit(p, tool)
		if concurrency > 0 {
			defer s.release(p.User)
		}
		name := e.Method
		if tool {
			name = e.Params.Name
		}
		a := e.Params.Arguments
		symbol := a.Symbol
		if symbol == "" {
			symbol = a.Underlying
		}
		if symbol == "" {
			symbol = a.Contract
		}
		if symbol == "" {
			symbol = strings.Join(a.Symbols, ",")
		}
		safe := func(v string) string {
			if len(v) > 128 || strings.Contains(v, "mcp_") || strings.Contains(v, "mbk_") {
				return "[redacted]"
			}
			return v
		}
		start := time.Now()
		id := random(16)
		log := slog.With("request_id", id, "user", p.User, "key_id", p.Key, "tool", safe(name))
		status := "active"
		if reason != "" {
			status = "limited"
		} else if tooLarge(e) {
			status = "failed"
			reason = "range"
		}
		_, err = s.db.Exec(`INSERT INTO calls(id,user,key_id,tool,symbol,interval,range_from,range_to,started,status,reason,concurrency) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, id, p.User, p.Key, safe(name), safe(symbol), safe(a.Interval), safe(a.From), safe(a.To), start.UnixMilli(), status, reason, concurrency)
		if err != nil {
			log.Error("MCP audit unavailable", "error", err)
			http.Error(w, "audit unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("X-Request-ID", id)
		if status != "active" {
			log.Warn("MCP rejected", "reason", reason)
			if status == "limited" {
				w.Header().Set("Retry-After", "60")
				http.Error(w, reason, http.StatusTooManyRequests)
			} else {
				http.Error(w, "query exceeds 100000 time buckets", http.StatusBadRequest)
			}
			return
		}
		log.Info("MCP start", "symbol", safe(symbol), "concurrency", concurrency)
		ctx, cancel := context.WithTimeout(r.Context(), time.Duration(s.limits.Seconds)*time.Second)
		defer cancel()
		out := &response{ResponseWriter: w, code: 200}
		status = "failed"
		defer func() {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				status = "timeout"
			} else if ctx.Err() != nil {
				status = "cancelled"
			}
			ms := time.Since(start).Milliseconds()
			_, err := s.db.Exec("UPDATE calls SET ended=?,status=?,duration_ms=?,rows=?,response_bytes=?,source=? WHERE id=?", time.Now().UnixMilli(), status, ms, out.rows, out.size, safe(out.source), id)
			if err != nil {
				log.Error("MCP audit completion failed", "error", err)
			}
			log.Info("MCP finish", "status", status, "duration_ms", ms, "rows", out.rows, "bytes", out.size, "source", safe(out.source))
		}()
		r = r.WithContext(ctx)
		r.Body = io.NopCloser(bytes.NewReader(b))
		next.ServeHTTP(out, r)
		if out.code < 400 && !out.failed {
			status = "success"
		}
	}
}
