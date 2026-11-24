package cell

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

type MeterEventJSON struct {
	ID          string    `json:"id"`
	OrgID       string    `json:"org_id"`
	Meter       string    `json:"meter"`
	Value       float64   `json:"value"`
	WindowStart time.Time `json:"window_start"`
	WindowEnd   time.Time `json:"window_end"`
}

type MeterList struct {
	Events []MeterEventJSON `json:"events"`
	Next   string           `json:"next,omitempty"`
}

func (a *Admin) listMeters(w http.ResponseWriter, r *http.Request) {
	if !a.authorize(r) {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	after := r.URL.Query().Get("after")
	limit := 500
	if s := r.URL.Query().Get("limit"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= 1000 {
			limit = n
		}
	}
	q := `select id::text, org_id::text, meter, value, window_start, window_end from flutics.meter_events`
	args := []any{}
	if after != "" {
		q += ` where id > $1`
		args = append(args, after)
	}
	q += ` order by id asc limit ` + strconv.Itoa(limit)
	rows, err := a.Svc.DB.Query(a.sys(r.Context()), q, args...)
	if err != nil {
		http.Error(w, "error", 500)
		return
	}
	defer rows.Close()
	out := MeterList{}
	var lastID string
	for rows.Next() {
		var e MeterEventJSON
		if err := rows.Scan(&e.ID, &e.OrgID, &e.Meter, &e.Value, &e.WindowStart, &e.WindowEnd); err != nil {
			http.Error(w, "error", 500)
			return
		}
		e.WindowStart = e.WindowStart.UTC()
		e.WindowEnd = e.WindowEnd.UTC()
		out.Events = append(out.Events, e)
		lastID = e.ID
	}
	if len(out.Events) == limit {
		out.Next = lastID
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}
