package api

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Tillcredit/tillcredit-indexer/internal/store"
)

// page is the /v2 list shape. NextCursor is null on the last page.
type page[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"next_cursor"`
}

// newPage cuts rows, read with one row more than limit, to a page. The extra row only shows
// whether another page exists.
func newPage[T any](rows []T, limit int, cursor func(T) string) page[T] {
	if len(rows) <= limit {
		return page[T]{Items: rows}
	}
	next := base64.RawURLEncoding.EncodeToString([]byte(cursor(rows[limit-1])))
	return page[T]{Items: rows[:limit], NextCursor: &next}
}

var errCursor = errors.New("bad cursor")

// decodeCursor returns the parts after kind, so a cursor of one list is refused by the other.
func decodeCursor(raw, kind string, parts int) ([]string, error) {
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, errCursor
	}
	f := strings.Split(string(b), "|")
	if len(f) != parts+1 || f[0] != kind {
		return nil, errCursor
	}
	return f[1:], nil
}

func parseEventCursor(raw string) (*store.EventPos, error) {
	if raw == "" {
		return nil, nil
	}
	f, err := decodeCursor(raw, "event", 2)
	if err != nil {
		return nil, err
	}
	ledger, err := strconv.ParseInt(f[0], 10, 64)
	// Postgres rejects NUL in text, which would turn a forged cursor into a 500.
	if err != nil || ledger < 1 || f[1] == "" || strings.Trim(f[1], "0123456789-") != "" {
		return nil, errCursor
	}
	return &store.EventPos{Ledger: ledger, ID: f[1]}, nil
}

func parseLotCursor(raw string) (int64, error) {
	if raw == "" {
		return 0, nil
	}
	f, err := decodeCursor(raw, "lot", 1)
	if err != nil {
		return 0, err
	}
	id, err := strconv.ParseInt(f[0], 10, 64)
	if err != nil || id < 1 {
		return 0, errCursor
	}
	return id, nil
}

func badCursor(w http.ResponseWriter) {
	writeError(w, http.StatusBadRequest, "bad_cursor", "cursor must be a next_cursor from this endpoint")
}

func (s *Server) activityV2(w http.ResponseWriter, r *http.Request) {
	limit, ok := limitParam(w, r)
	if !ok {
		return
	}
	pos, err := parseEventCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		badCursor(w)
		return
	}
	rows, err := s.store.ActivityBefore(r.Context(), pos, limit+1)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newPage(rows, limit, func(a store.Activity) string {
		return "event|" + strconv.FormatInt(a.Ledger, 10) + "|" + a.ID
	}))
}

func (s *Server) lotsV2(w http.ResponseWriter, r *http.Request) {
	buyer, status, ok := lotFilter(w, r)
	if !ok {
		return
	}
	limit, ok := limitParam(w, r)
	if !ok {
		return
	}
	before, err := parseLotCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		badCursor(w)
		return
	}
	rows, err := s.store.LotsBefore(r.Context(), buyer, status, before, limit+1)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newPage(rows, limit, func(l store.Lot) string {
		return "lot|" + strconv.FormatInt(l.ID, 10)
	}))
}
