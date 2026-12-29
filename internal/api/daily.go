package api

import (
	"net/http"
	"time"
)

const (
	defaultDays = 30
	maxDays     = 366
)

// dayRange reads ?from= and ?to= as UTC days. By default it covers the 30 days ending at to,
// and to is today.
func dayRange(w http.ResponseWriter, r *http.Request, now time.Time) (from, to time.Time, ok bool) {
	q := r.URL.Query()
	to = now.UTC().Truncate(24 * time.Hour)
	var err error
	if v := q.Get("to"); v != "" {
		if to, err = time.Parse(time.DateOnly, v); err != nil {
			writeError(w, http.StatusBadRequest, "bad_date", "to must be a date like 2026-12-31")
			return from, to, false
		}
	}
	from = to.AddDate(0, 0, 1-defaultDays)
	if v := q.Get("from"); v != "" {
		if from, err = time.Parse(time.DateOnly, v); err != nil {
			writeError(w, http.StatusBadRequest, "bad_date", "from must be a date like 2026-12-01")
			return from, to, false
		}
	}
	if from.After(to) || !to.Before(from.AddDate(0, 0, maxDays)) {
		writeError(w, http.StatusBadRequest, "bad_range", "from must not be after to, and at most 366 days can be read at once")
		return from, to, false
	}
	return from, to, true
}

func (s *Server) statsDaily(w http.ResponseWriter, r *http.Request) {
	from, to, ok := dayRange(w, r, time.Now())
	if !ok {
		return
	}
	d, err := s.store.Daily(r.Context(), from, to)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}
