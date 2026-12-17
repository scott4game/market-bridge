package mcpaccess

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestIsolationAndRecovery(t *testing.T) {
	dir := t.TempDir()
	limits := Limits{RPM: 600, Concurrent: 1, Global: 2, Seconds: 60, Days: 30}
	db, err := Open(dir, limits)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	create := func(user string) string {
		if err := db.Change("user create", user, "", 0, 0); err != nil {
			t.Fatal(err)
		}
		key, err := db.CreateKey(user, "key")
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	a, b := create("a"), create("b")
	another, err := db.CreateKey("a", "second")
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan bool, 1)
	hold, release := context.WithCancel(t.Context())
	defer release()
	done := make(chan int, 1)
	const call = `{"method":"tools/call","params":{"name":"get_bars","arguments":{"symbol":"NVDA","interval":"1m","limit":1,"from":"2026-01-01T00:00:00Z","to":"2026-01-02T00:00:00Z"}}}`
	test := func(key, body string) int {
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		db.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if key == a {
				if hold.Err() == nil {
					entered <- true
					<-hold.Done()
				} else {
					<-r.Context().Done()
				}
				return
			}
			w.Write([]byte(`{"result":{"structuredContent":{"count":5,"source":"mock"}}}`))
		})).ServeHTTP(w, r)
		return w.Code
	}
	go func() { done <- test(a, call) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("not admitted")
	}
	if test(another, call) != 429 || test(b, call) != 200 {
		t.Fatal("per-user limit")
	}
	if test(b, strings.Replace(call, "2026-01-02", "2026-12-01", 1)) != 400 {
		t.Fatal("unbounded history")
	}
	report := func(action, user, status string) []map[string]any {
		rows, err := db.Report(action, user, status, time.Hour, 0)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	if len(report("active", "", "")) != 1 {
		t.Fatal("missing active")
	}
	release()
	<-done
	// Exercise the real timeout independently of the concurrent requests above.
	db.limits.Seconds = 1
	test(a, call)
	if len(report("logs", "a", "timeout")) != 1 || len(report("usage", "", "")) != 2 {
		t.Fatal("missing audit")
	}
	p, err := db.Authenticate(t.Context(), a)
	if err != nil {
		t.Fatal(err)
	}
	if db.Change("key revoke", "", p.Key, 0, 0) != nil || test(a, call) != 401 || test(another, call) != 200 {
		t.Fatal("rotation")
	}
	if db.Change("user disable", "a", "", 0, 0) != nil || test(another, call) != 401 {
		t.Fatal("disable")
	}
	if _, err := db.db.Exec("INSERT INTO calls(id,user,started,status) VALUES('lost','b',?,'active')", time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir, limits)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if len(report("active", "", "")) != 1 {
		t.Fatal("admin changed audit")
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	if err := reopened.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if len(report("logs", "b", "interrupted")) != 1 {
		t.Fatal("recovery")
	}
}
