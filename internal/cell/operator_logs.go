package cell

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/opslog"
)

func (a *Admin) listOperatorLogs(w http.ResponseWriter, r *http.Request) {
	if !a.authorize(r) {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	if a.OperatorLogs == nil {
		http.Error(w, "error", 503)
		return
	}
	q := r.URL.Query()
	f := opslog.QueryFilter{Limit: queryLimit(q)}
	if v := strings.TrimSpace(q.Get("since")); v != "" {
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			if t2, err2 := time.Parse(time.RFC3339, v); err2 == nil {
				t = t2
			} else {
				writeErr(w, 400, ErrBadRequest)
				return
			}
		}
		f.Since = &t
	}
	f.Level = strings.TrimSpace(q.Get("level"))
	f.StatusClass = strings.TrimSpace(q.Get("status_class"))
	f.Route = strings.TrimSpace(q.Get("route"))
	f.RequestID = strings.TrimSpace(q.Get("request_id"))
	rows, err := a.OperatorLogs.QueryAccess(a.sys(r.Context()), f)
	if err != nil {
		http.Error(w, "error", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"entries": rows})
}

func queryLimit(q map[string][]string) int {
	v := strings.TrimSpace(first(q["limit"]))
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0
	}
	return n
}

func first(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}
