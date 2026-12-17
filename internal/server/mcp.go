package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/scott4game/market-bridge/internal/buildinfo"
	"github.com/scott4game/market-bridge/internal/market"
	"github.com/scott4game/market-bridge/internal/marketmcp"
)

// toolResponse retains typed histories and partial-data metadata without a
// second network request or a second charge to the caller's request quota.
type toolResponse struct {
	header http.Header
	status int
	value  any
}

func (w *toolResponse) Header() http.Header         { return w.header }
func (w *toolResponse) WriteHeader(status int)      { w.status = status }
func (w *toolResponse) Write(p []byte) (int, error) { return len(p), nil }

func invokeTool(fn http.Handler, r *http.Request) (map[string]any, error) {
	w := &toolResponse{header: make(http.Header)}
	fn.ServeHTTP(w, r)
	if w.status != 200 {
		return nil, fmt.Errorf("market query failed (HTTP %d); check parameters and provider availability", w.status)
	}
	if out, ok := w.value.(map[string]any); ok && r.Method == http.MethodPost {
		return out, nil
	}
	// The common options paginator consumes JSON rows, just like go-client.
	raw, err := json.Marshal(w.value)
	var out map[string]any
	if err != nil || json.Unmarshal(raw, &out) != nil || out == nil {
		return nil, errors.New("invalid market response")
	}
	return out, nil
}

func (h *HTTP) mountMCP(mux *http.ServeMux) {
	// Only these fixed read operations can be reached by the shared tools.
	reads := http.NewServeMux()
	reads.HandleFunc("GET /v1/live/trades/{symbol}", h.recentTrades)
	reads.HandleFunc("GET /v1/options/contracts", h.optionContracts)
	reads.HandleFunc("GET /v1/options/bars/{contract}", h.optionBars)
	reads.HandleFunc("GET /v1/providers/status", h.providerStatus)
	tools := marketmcp.Tools{News: h.News, RedactSources: true,
		Get: func(ctx context.Context, path string, q url.Values) (map[string]any, error) {
			r, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
			if err != nil {
				return nil, err
			}
			r.URL.RawQuery = q.Encode()
			out, err := invokeTool(reads, r)
			if err != nil {
				return nil, err
			}
			// GET returns a detached JSON tree; never edit the provider's maps.
			switch {
			case path == "/v1/providers/status":
				return anonymousStatus(out), nil
			case strings.HasPrefix(path, "/v1/options/"):
				out["source"] = marketmcp.DisplaySource
				for _, field := range []string{"contracts", "bars"} {
					rows, _ := out[field].([]any)
					for _, row := range rows {
						if item, ok := row.(map[string]any); ok {
							item["source"] = marketmcp.DisplaySource
						}
					}
				}
			}
			return out, nil
		},
		Bars: func(ctx context.Context, spec market.DatasetSpec) (map[string]any, error) {
			body, err := json.Marshal(map[string]any{"spec": spec})
			if err != nil {
				return nil, err
			}
			r, err := http.NewRequestWithContext(ctx, http.MethodPost, "/v1/history/bars", bytes.NewReader(body))
			if err != nil {
				return nil, err
			}
			out, err := invokeTool(http.HandlerFunc(h.historyBars), r)
			if err != nil {
				return nil, err
			}
			out = maps.Clone(out)
			out["source"] = marketmcp.DisplaySource
			if msg, ok := out["warning"].(string); ok {
				out["warning"] = marketmcp.RedactMessage(msg)
			}
			if detail, ok := out["warning_details"].(*market.DataError); ok && detail != nil {
				copy := *detail
				copy.Message = marketmcp.RedactMessage(detail.Message)
				out["warning_details"] = &copy
			}
			return out, nil
		}}
	transport := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		s := mcp.NewServer(&mcp.Implementation{Name: "market-bridge-server", Version: buildinfo.Current().Version}, nil)
		tools.Bind(s, func(string) bool { return true })
		return s
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, PropagateRequestCancellation: true, MaxRequestBodyBytes: 1 << 20, DisableLocalhostProtection: true})
	mux.HandleFunc("/mcp", h.MCP.Handler(transport))
}

// Build a new, allowlisted status tree rather than exposing new upstream
// diagnostics or provider-specific keys when REST adds fields.
func anonymousStatus(raw map[string]any) map[string]any {
	out := map[string]any{}
	if status, ok := raw["status"].(string); ok {
		out["status"] = marketmcp.RedactMessage(status)
	}
	for key, alias := range map[string]string{
		"hk": "hk", "ashare": "ashare", "index": "index", "options": "options",
		"options_live": "options_live", "longbridge": "live", "binance": "crypto", "fmp_news": "news",
	} {
		if data, ok := raw[key].(map[string]any); ok {
			out[alias] = anonymousCapability(data)
		}
	}
	policy, _ := raw["history_policy"].(map[string]any)
	routes, _ := policy["routes"].(map[string]any)
	us, _ := routes["us"].(map[string]any)
	name, _ := us["provider"].(string)
	if name == "" {
		name = "massive"
	}
	if history, ok := raw[name].(map[string]any); ok {
		out["us"] = anonymousCapability(history)
	} else if us != nil {
		summary := anonymousCapability(us)
		summary["state"] = "unavailable"
		if name == "mock" {
			summary["state"] = "enabled"
		}
		out["us"] = summary
	}
	if policy != nil {
		clean := map[string]any{}
		for _, key := range []string{"us", "hk", "ashare", "index", "binance"} {
			if route, ok := routes[key].(map[string]any); ok {
				if key == "binance" {
					key = "crypto"
				}
				clean[key] = anonymousCapability(route)
			}
		}
		out["history_policy"] = map[string]any{"cooldown_seconds": policy["cooldown_seconds"], "providers": map[string]any{}, "routes": clean}
	}
	return out
}

func anonymousCapability(data map[string]any) map[string]any {
	result := map[string]any{"provider": ""}
	if _, ok := data["plan"]; ok {
		result["plan"] = ""
	}
	for _, key := range []string{"state", "history_enabled", "max_years", "configured", "last_query_success_at", "last_error", "error", "connected_at", "subscribed_symbols", "reconnects", "depth_enabled", "polling_interval", "last_poll_at", "last_success_at", "last_article_at", "consecutive_failures"} {
		if v, ok := data[key]; ok {
			switch value := v.(type) {
			case string:
				result[key] = marketmcp.RedactMessage(value)
			case float64, bool, nil:
				result[key] = value
			}
		}
	}
	if routes, ok := data["routes"].(map[string]any); ok {
		indexes := map[string]any{}
		for symbol, v := range routes {
			if route, ok := v.(map[string]any); ok && strings.HasPrefix(symbol, "I:") {
				indexes[symbol] = anonymousCapability(route)
			}
		}
		result["routes"] = indexes
	}
	return result
}
