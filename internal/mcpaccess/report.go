package mcpaccess

import (
	"fmt"
	"time"
)

// Report uses a window function for exact nearest-rank P95 without loading
// every request into the management process.
func (s *Store) Report(action, user, status string, since time.Duration, slow int) ([]map[string]any, error) {
	var query string
	var args []any
	cutoff := time.Now().Add(-since).UnixMilli()
	switch action {
	case "user list":
		query = "SELECT name,enabled,coalesce(rpm,?) rpm,coalesce(concurrent,?) concurrent FROM users ORDER BY name"
		args = []any{s.limits.RPM, s.limits.Concurrent}
	case "key list":
		query = "SELECT user,id,name,revoked FROM keys WHERE (?='' OR user=?)"
		args = []any{user, user}
	case "usage":
		query = `WITH ranked AS (
 SELECT *, row_number() OVER(PARTITION BY user ORDER BY duration_ms IS NULL,duration_ms) AS rn,
 count(duration_ms) OVER(PARTITION BY user) AS n FROM calls WHERE started>=? AND (?='' OR user=?))
 SELECT user,count(*) requests,max(concurrency) peak_concurrency,
 max(CASE WHEN rn=(95*n+99)/100 THEN duration_ms END) p95_ms,
 total(response_bytes) response_bytes,total(rows) rows,sum(status='failed') failures,
 sum(status='timeout') timeouts,sum(status='limited') limited,sum(status='interrupted') interrupted,
 sum(status='active') active FROM ranked GROUP BY user ORDER BY response_bytes DESC,requests DESC`
		args = []any{cutoff, user, user}
	case "logs", "active":
		if action == "active" {
			status = "active"
			cutoff = 0
		}
		query = `SELECT id request_id,user,key_id,tool,symbol,interval,range_from,range_to,started started_ms,ended ended_ms,status,reason,duration_ms,rows,response_bytes,source,concurrency FROM calls
 WHERE started>=? AND (?='' OR user=?) AND (?='' OR status=?) AND (?=0 OR duration_ms>=?) ORDER BY started DESC LIMIT 500`
		args = []any{cutoff, user, user, status, status, slow, slow}
	default:
		return nil, fmt.Errorf("unknown report %q", action)
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for rows.Next() {
		v := make([]any, len(cols))
		ptr := make([]any, len(cols))
		for i := range v {
			ptr[i] = &v[i]
		}
		if err := rows.Scan(ptr...); err != nil {
			return nil, err
		}
		item := map[string]any{}
		for i, k := range cols {
			item[k] = v[i]
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
