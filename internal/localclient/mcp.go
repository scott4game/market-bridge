package localclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/scott4game/market-bridge/internal/market"
	"github.com/scott4game/market-bridge/internal/marketmcp"
	"net"
	"net/http"
	"net/url"
	"strings"
)

func bindMCP[I any](s *mcp.Server, name, description string, call func(context.Context, I) (map[string]any, error)) {
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: description, Meta: mcp.Meta{"gateway/policy": "query"}, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, _ *mcp.CallToolRequest, input I) (*mcp.CallToolResult, map[string]any, error) {
			result, err := call(ctx, input)
			return nil, result, err
		})
}

func (h *HTTP) mcpHandler() http.Handler { return h.mcpAccessHandler(false) }

// Remote transport is only mounted behind RemoteHandler authentication.
func (h *HTTP) mcpAccessHandler(remote bool) http.Handler {
	build := func(r *http.Request) *mcp.Server {
		s := mcp.NewServer(&mcp.Implementation{Name: "market-bridge", Version: "1.0.0"}, nil)
		h.bindOptionsLiveMCP(s)
		h.bindPluginMCP(s)
		tools := marketmcp.Tools{Get: h.mcpServerJSON, Bars: func(ctx context.Context, spec market.DatasetSpec) (map[string]any, error) {
			bars, source, fetchErr := h.Cache.Bars(ctx, spec)
			if fetchErr != nil && len(bars) == 0 {
				return nil, fmt.Errorf("historical bars unavailable: %s", market.SafeErrorMessage(fetchErr.Error()))
			}
			out := map[string]any{"bars": bars, "source": source}
			if fetchErr != nil {
				out = market.WithDataWarning(out, fetchErr)
			}
			return out, nil
		}}
		if h.News != nil {
			tools.News = h.News.Service
		}
		tools.Bind(s, func(string) bool { return true })
		h.MCPBackends.bind(r.Context(), s)
		return s
	}
	transport := mcp.NewStreamableHTTPHandler(build, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, PropagateRequestCancellation: true, MaxRequestBodyBytes: 1 << 20, DisableLocalhostProtection: remote})
	if remote {
		return transport
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, _, err := net.SplitHostPort(r.RemoteAddr)
		host := r.Host
		if hostname, _, e := net.SplitHostPort(host); e == nil {
			host = hostname
		}
		if err != nil || !isAllowedMCPPeer(peer, h.Cache.cfg.MCPAllowDocker) || !(strings.EqualFold(host, "localhost") || isLoopback(host)) {
			http.Error(w, "MCP is restricted to localhost", http.StatusForbidden)
			return
		}
		transport.ServeHTTP(w, r)
	})
}

func isLoopback(host string) bool { ip := net.ParseIP(host); return ip != nil && ip.IsLoopback() }

func isAllowedMCPPeer(host string, allowDocker bool) bool {
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || allowDocker && ip.IsPrivate())
}

func (h *HTTP) mcpServerJSON(ctx context.Context, path string, q url.Values) (map[string]any, error) {
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	raw, status, err := h.Cache.ServerJSON(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, errors.New("upstream request failed; check client and provider status")
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("upstream request failed (HTTP %d); check provider availability and access permissions", status)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return nil, errors.New("upstream returned an invalid response")
	}
	return out, nil
}
