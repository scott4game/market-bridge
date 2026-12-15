package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/scott4game/market-bridge/internal/access"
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
	tools := marketmcp.Tools{News: h.News,
		Get: func(ctx context.Context, path string, q url.Values) (map[string]any, error) {
			r, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
			if err != nil {
				return nil, err
			}
			r.URL.RawQuery = q.Encode()
			return invokeTool(reads, r)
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
			return invokeTool(http.HandlerFunc(h.historyBars), r)
		}}
	transport := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		s := mcp.NewServer(&mcp.Implementation{Name: "market-bridge-server", Version: buildinfo.Current().Version}, nil)
		p, ok := access.PrincipalFromContext(r.Context())
		tools.Bind(s, func(scope string) bool { return ok && p.HasScope(scope) })
		return s
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, PropagateRequestCancellation: true, MaxRequestBodyBytes: 1 << 20, DisableLocalhostProtection: true})
	protect := func(scope string, fn http.HandlerFunc) http.HandlerFunc {
		secured := h.auth(scope, fn)
		return func(w http.ResponseWriter, r *http.Request) {
			if h.Access == nil || len(r.Header.Values("Authorization")) != 1 || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				writeJSON(w, 401, map[string]string{"error": "personal Bearer key required"})
				return
			}
			secured(w, r)
		}
	}
	mux.HandleFunc("/mcp", protect("", transport.ServeHTTP))
	mux.HandleFunc("GET /v1/storage/status", protect("profile:read", h.storageCapabilities))
}
