package server

import (
	"bytes"

	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/scott4game/market-bridge/internal/access"
	"github.com/scott4game/market-bridge/internal/news"
	"github.com/scott4game/market-bridge/internal/provider"

	"github.com/scott4game/market-bridge/internal/mcpaccess"
)

func TestServerMCP(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	auth, err := access.Open(dir+"/auth.db", "admin-secret")
	if err != nil {
		t.Fatal(err)
	}
	defer auth.Close()
	user, err := auth.CreateUser(ctx, "research", "member")
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := auth.CreateKey(ctx, user.Name, "test", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(dir, &provider.Router{US: &provider.Mock{Version: "mock"}})
	if err != nil {
		t.Fatal(err)
	}
	options, err := OpenOptionCatalog(dir+"/options.db", &fakeOptionsProvider{})
	if err != nil {
		t.Fatal(err)
	}
	defer options.Close()
	articles, err := news.OpenStore(dir + "/news.db")
	if err != nil {
		t.Fatal(err)
	}
	defer articles.Close()
	h := &HTTP{Access: auth, Limiter: access.NewLimiter(), Store: store, Options: options, News: news.NewService(articles, nil, 0, 0), RecentTrades: &fakeRecentTrades{}}
	handler := h.Handler()
	request := func(path, authHeader string, body any, status int) map[string]any {
		t.Helper()
		b, _ := json.Marshal(body)
		method := "POST"
		if body == nil {
			method = "GET"
		}
		r := httptest.NewRequest(method, "https://market.example"+path, bytes.NewReader(b))
		r.Header.Set("Authorization", authHeader)
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("MCP-Protocol-Version", "2025-11-25")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: %d: %s", path, w.Code, w.Body.String())
		}
		var out map[string]any
		if status == 200 && json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("bad response %s", w.Body.String())
		}
		return out
	}
	bearer := "Bearer " + key
	request("/mcp", bearer, "", 404)
	db, err := mcpaccess.Open(dir, mcpaccess.Limits{RPM: 600, Concurrent: 8, Global: 32, Seconds: 120, Days: 30})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.Change("user create", "research", "", 0, 0); err != nil {
		t.Fatal(err)
	}
	token, err := db.CreateKey("research", "test")
	if err != nil {
		t.Fatal(err)
	}
	h.MCP = db
	bearer = "Bearer " + token
	handler = h.Handler()
	for _, v := range []string{"", "Bearer invalid", key, "Bearer " + key, "Bearer admin-secret", token} {
		request("/mcp", v, "", 401)
	}
	request("/v1/storage/status", bearer, nil, 404)
	request("/v1/me", bearer, nil, 401)
	rpc := func(method string, params any) map[string]any {
		t.Helper()
		return request("/mcp", bearer, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}, 200)
	}
	result := func(msg map[string]any) map[string]any {
		t.Helper()
		v, ok := msg["result"].(map[string]any)
		if !ok || v["isError"] == true {
			t.Fatalf("RPC failure %+v", msg)
		}
		return v
	}
	result(rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]string{"name": "research", "version": "1"}}))
	request("/mcp", bearer, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}, 202)
	if len(result(rpc("tools/list", map[string]any{}))["tools"].([]any)) != 6 {
		t.Fatal("wrong tool count")
	}
	bars := map[string]any{"symbol": "NVDA", "interval": "1d", "from": "2026-08-03T00:00:00Z", "to": "2026-08-10T00:00:00Z", "limit": 1}
	for _, tc := range []struct {
		name, field string
		args        map[string]any
	}{
		{"get_bars", "bars", bars}, {"get_recent_trades", "trades", map[string]any{"symbol": "NVDA"}},
		{"get_news", "news", map[string]any{}}, {"get_provider_status", "status", map[string]any{}},
		{"get_option_contracts", "contracts", map[string]any{"underlying": "NVDA"}},
		{"get_option_bars", "bars", map[string]any{"contract": "O:NVDA261002P00190000", "from": "2026-08-27", "to": "2026-08-30"}},
	} {
		data := result(rpc("tools/call", map[string]any{"name": tc.name, "arguments": tc.args}))["structuredContent"].(map[string]any)
		if _, ok := data[tc.field]; !ok {
			t.Fatalf("%s: %+v", tc.name, data)
		}
		if tc.name == "get_bars" {
			rest := request("/v1/history/bars", "Bearer "+key, map[string]any{"spec": data["spec"]}, 200)["bars"].([]any)
			if len(rest) < 2 || data["truncated"] != true || data["count"] != float64(1) || data["bars"].([]any)[0].(map[string]any)["timestamp"] != rest[len(rest)-1].(map[string]any)["timestamp"] {
				t.Fatal(data)
			}
		}
	}
	if err = db.Change("quota set", "research", "", 1, 1); err != nil {
		t.Fatal(err)
	}
	request("/mcp", bearer, map[string]any{"method": "ping"}, 429)
}
