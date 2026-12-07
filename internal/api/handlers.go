package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/stellar/go-stellar-sdk/strkey"
)

func validAddress(a string) bool {
	return strkey.IsValidEd25519PublicKey(a) || strkey.IsValidContractAddress(a)
}

// addressParam reads and validates the {address} URL parameter.
func addressParam(w http.ResponseWriter, r *http.Request) (string, bool) {
	a := chi.URLParam(r, "address")
	if !validAddress(a) {
		writeError(w, http.StatusBadRequest, "bad_address", "address must be a G… account or C… contract id")
		return "", false
	}
	return a, true
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	h, err := s.store.Health(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h)
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.Stats(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) activity(w http.ResponseWriter, r *http.Request) {
	limit := 20
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			writeError(w, http.StatusBadRequest, "bad_limit", "limit must be 1–200")
			return
		}
		limit = n
	}
	a, err := s.store.Activity(r.Context(), limit)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) farmer(w http.ResponseWriter, r *http.Request) {
	a, ok := addressParam(w, r)
	if !ok {
		return
	}
	h, err := s.store.Farmer(r.Context(), a)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h)
}

func (s *Server) dealers(w http.ResponseWriter, r *http.Request) {
	d, err := s.store.Dealers(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) dealerRedemptions(w http.ResponseWriter, r *http.Request) {
	a, ok := addressParam(w, r)
	if !ok {
		return
	}
	d, err := s.store.DealerRedemptions(r.Context(), a)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) funder(w http.ResponseWriter, r *http.Request) {
	a, ok := addressParam(w, r)
	if !ok {
		return
	}
	f, err := s.store.Funder(r.Context(), a)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

var lotStatuses = map[string]bool{"": true, "open": true, "paid": true, "settled": true, "cancelled": true}

func (s *Server) lots(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	buyer, status := q.Get("buyer"), q.Get("status")
	if buyer != "" && !validAddress(buyer) {
		writeError(w, http.StatusBadRequest, "bad_address", "buyer must be a G… or C… address")
		return
	}
	if !lotStatuses[status] {
		writeError(w, http.StatusBadRequest, "bad_status", "status must be open, paid, settled or cancelled")
		return
	}
	l, err := s.store.Lots(r.Context(), buyer, status)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func (s *Server) lot(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "bad_id", "lot id must be a positive integer")
		return
	}
	d, err := s.store.Lot(r.Context(), id)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) onboard(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Address string `json:"address"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_body", "body must be {\"address\": \"G…\"}")
		return
	}
	if !strkey.IsValidEd25519PublicKey(body.Address) {
		writeError(w, http.StatusBadRequest, "bad_address", "address must be a G… account")
		return
	}
	res, err := s.demo.Onboard(r, body.Address)
	if err != nil {
		if ue, ok := err.(UserError); ok {
			writeError(w, ue.Status, ue.Code, ue.Message)
			return
		}
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// UserError is an error whose message is safe to show to the caller.
type UserError struct {
	Status  int
	Code    string
	Message string
}

func (e UserError) Error() string { return e.Message }
