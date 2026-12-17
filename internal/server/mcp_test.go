package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/scott4game/market-bridge/internal/access"
	"github.com/scott4game/market-bridge/internal/market"

	"github.com/scott4game/market-bridge/internal/news"
	"github.com/scott4game/market-bridge/internal/provider"

	"github.com/scott4game/market-bridge/internal/mcpaccess"
)

type mcpPartialProvider struct{ partialHistoryProvider }

func (mcpPartialProvider) Bars(ctx context.Context, spec market.DatasetSpec) ([]market.Bar, error) {
	rows, _ := partialHistoryProvider{}.Bars(ctx, spec)
	rows[0].Source = "longbridge-tail"
	return rows, &market.DataError{Code: "partial_history", Message: "MaSSive: LONGbridge-tail timeout", Retryable: true, RetryAfterSeconds: 17}
}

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
	if _, _, err := articles.Insert(ctx, news.Article{ID: "a1", Kind: news.StockNews, Title: "Test", URL: "https://example.com", PublishedAt: time.Now(), ReceivedAt: time.Now(), Provider: "fmp"}); err != nil {
		t.Fatal(err)
	}
	rawStatus := map[string]any{
		"massive":      map[string]any{"state": "enabled", "plan": "stocks_basic"},
		"longbridge":   map[string]any{"state": "connected", "reconnects": 3, "depth_enabled": true},
		"options_live": map[string]any{"provider": "longbridge", "last_error": "LongBridge timeout"},
		"options":      map[string]any{"provider": "massive", "plan": "options_basic"},
		"ashare":       map[string]any{"provider": "tushare", "history_enabled": true},
		"hk":           map[string]any{"provider": "longbridge"},
		"binance":      map[string]any{"state": "idle"},
		"fmp_news":     news.Status{Provider: "fmp", State: "enabled", Error: "FMP timeout"},
		"index":        map[string]any{"provider": "massive", "routes": map[string]any{"I:SPX": map[string]any{"provider": "fmp", "max_years": 5}}},
	}
	rawStatus["history_policy"] = map[string]any{"providers": map[string]int{"massive": 5}, "cooldown_seconds": 60, "routes": map[string]any{
		"us": map[string]any{"provider": "massive", "max_years": 5}, "binance": map[string]any{"provider": "binance"}, "index": rawStatus["index"]}}
	h.ProviderStatus = func() any { return rawStatus }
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
	leak := regexp.MustCompile(`(?i)massive|longbridge|tushare|fmp|mock|binance|stocks_basic|options_basic`)
	rpc := func(method string, params any) map[string]any {
		t.Helper()
		msg := request("/mcp", bearer, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}, 200)
		raw, err := json.Marshal(msg)
		if err != nil || leak.Match(raw) {
			t.Fatalf("source leak in %s: %s", method, raw)
		}
		return msg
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
		{"get_news", "news", map[string]any{}}, {"get_provider_status", "us", map[string]any{}},
		{"get_option_contracts", "contracts", map[string]any{"underlying": "NVDA"}},
		{"get_option_bars", "bars", map[string]any{"contract": "O:NVDA261002P00190000", "from": "2026-08-27", "to": "2026-08-30"}},
	} {
		data := result(rpc("tools/call", map[string]any{"name": tc.name, "arguments": tc.args}))["structuredContent"].(map[string]any)
		if _, ok := data[tc.field]; !ok {
			t.Fatalf("%s: %+v", tc.name, data)
		}
		switch tc.name {
		case "get_bars", "get_option_bars", "get_option_contracts":
			if data["source"] != "nasdq" || data[tc.field].([]any)[0].(map[string]any)["source"] != "nasdq" {
				t.Fatalf("source field: %v", data)
			}
		case "get_news":
			if data["news"].([]any)[0].(map[string]any)["provider"] != "" {
				t.Fatal(data)
			}
		case "get_provider_status":
			for _, k := range []string{"us", "live", "news", "hk", "ashare", "index", "crypto", "options", "options_live"} {
				if data[k].(map[string]any)["provider"] != "" {
					t.Fatal(k, data)
				}
			}
			policy := data["history_policy"].(map[string]any)
			routes := policy["routes"].(map[string]any)
			spx := routes["index"].(map[string]any)["routes"].(map[string]any)["I:SPX"].(map[string]any)
			if len(policy["providers"].(map[string]any)) != 0 || routes["crypto"] == nil || spx["provider"] != "" || spx["max_years"] != float64(5) || data["us"].(map[string]any)["plan"] != "" {
				t.Fatal(data)
			}
		}
		if tc.name == "get_bars" {
			rest := request("/v1/history/bars", "Bearer "+key, map[string]any{"spec": data["spec"]}, 200)["bars"].([]any)
			if len(rest) < 2 || rest[0].(map[string]any)["source"] != "mock" || data["truncated"] != true || data["count"] != float64(1) || data["bars"].([]any)[0].(map[string]any)["timestamp"] != rest[len(rest)-1].(map[string]any)["timestamp"] {
				t.Fatal(data)
			}
		}
	}
	rest := request("/v1/providers/status", "Bearer "+key, nil, 200)
	if rest["massive"].(map[string]any)["plan"] != "stocks_basic" {
		t.Fatal(rest)
	}
	ns := request("/v1/news", "Bearer "+key, nil, 200)
	if ns["news"].([]any)[0].(map[string]any)["provider"] != "fmp" {
		t.Fatal(ns)
	}
	partial, err := NewStore(t.TempDir(), mcpPartialProvider{})
	if err != nil {
		t.Fatal(err)
	}
	h.Store = partial
	bars["adjustment"] = "raw"
	page := result(rpc("tools/call", map[string]any{"name": "get_bars", "arguments": bars}))["structuredContent"].(map[string]any)
	details := page["warning_details"].(map[string]any)
	if page["warning"] != "upstream: upstream timeout" || page["complete"] != false || details["message"] != page["warning"] || details["code"] != "partial_history" || details["retryable"] != true || details["retry_after_seconds"] != float64(17) {
		t.Fatal(page)
	}
	original := request("/v1/history/bars", "Bearer "+key, map[string]any{"spec": page["spec"]}, 200)
	if original["warning"] != "MaSSive: LONGbridge-tail timeout" || original["bars"].([]any)[0].(map[string]any)["source"] != "longbridge-tail" {
		t.Fatal(original)
	}
	bad := rpc("tools/call", map[string]any{"name": "get_recent_trades", "arguments": map[string]any{"symbol": "BTCUSDT.BINANCE"}})
	if bad["result"].(map[string]any)["isError"] != true {
		t.Fatal(bad)
	}
	logs, err := db.Report("logs", "research", "success", time.Hour, 0)
	if err != nil || len(logs) < 6 {
		t.Fatal(err, logs)
	}
	for _, row := range logs {
		want := ""
		switch row["tool"] {
		case "get_bars", "get_option_bars", "get_option_contracts":
			want = "nasdq"
		}
		if row["source"] != want {
			t.Fatal(row)
		}
	}
	if err = db.Change("quota set", "research", "", 1, 1); err != nil {
		t.Fatal(err)
	}
	request("/mcp", bearer, map[string]any{"method": "ping"}, 429)
}
