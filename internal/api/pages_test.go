package api

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tillcredit/tillcredit-indexer/internal/events"
	"github.com/Tillcredit/tillcredit-indexer/internal/metrics"
	"github.com/Tillcredit/tillcredit-indexer/internal/store"
)

func TestActivityPagesCoverEverythingOnce(t *testing.T) {
	srv, st := setup(t)
	ctx := context.Background()
	all, err := st.Activity(ctx, 200)
	if err != nil {
		t.Fatal(err)
	}
	// A page size that divides the total must not end with an empty page.
	for _, limit := range []int{1, 7, len(all), 200} {
		var got []string
		cursor, pages := "", 0
		for {
			var p page[store.Activity]
			if code := get(t, srv, fmt.Sprintf("/v2/activity?limit=%d&cursor=%s", limit, cursor), &p); code != 200 {
				t.Fatalf("limit %d: %d", limit, code)
			}
			pages++
			for _, a := range p.Items {
				got = append(got, a.ID)
			}
			if p.NextCursor == nil {
				break
			}
			cursor = *p.NextCursor
		}
		if want := (len(all) + limit - 1) / limit; pages != want || len(got) != len(all) {
			t.Fatalf("limit %d: %d pages, %d events; want %d, %d", limit, pages, len(got), want, len(all))
		}
		for i, a := range all {
			if got[i] != a.ID {
				t.Fatalf("limit %d: event %d is %s, want %s", limit, i, got[i], a.ID)
			}
		}
	}
}

func TestPagingIsNotDisturbedByNewEvents(t *testing.T) {
	srv, st := setup(t)
	var first, second page[store.Activity]
	get(t, srv, "/v2/activity?limit=2", &first)
	want, err := st.Activity(context.Background(), 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApplyPage(context.Background(), []events.Event{
		event("page-new", "deposited", []any{somebody}, map[string]any{"amount": "1", "shares": "1"}),
	}, "c", 9_999_999); err != nil {
		t.Fatal(err)
	}
	get(t, srv, "/v2/activity?limit=2&cursor="+*first.NextCursor, &second)
	if second.Items[0].ID != want[2].ID || second.Items[1].ID != want[3].ID {
		t.Fatalf("page moved: %+v", second.Items)
	}
}

func TestLotPagesKeepTheFilter(t *testing.T) {
	srv, st := setup(t)
	lot := func(id string) map[string]any {
		return map[string]any{"crop": "maize", "price_per_kg": "1", "lot_id": id}
	}
	for _, id := range []string{"901", "902", "903"} {
		if _, err := st.ApplyPage(context.Background(), []events.Event{
			event("lot-"+id, "lot_created", []any{id, somebody}, lot(id)),
		}, "c", 9_999_999); err != nil {
			t.Fatal(err)
		}
	}
	var a, b page[store.Lot]
	get(t, srv, "/v2/lots?limit=2&status=open&buyer="+somebody, &a)
	if len(a.Items) != 2 || a.Items[0].ID != 903 || a.NextCursor == nil {
		t.Fatalf("first page: %+v", a)
	}
	get(t, srv, "/v2/lots?limit=2&status=open&buyer="+somebody+"&cursor="+*a.NextCursor, &b)
	if len(b.Items) != 1 || b.Items[0].ID != 901 || b.NextCursor != nil {
		t.Fatalf("second page: %+v", b)
	}
}

func TestForgedCursorsAreRefused(t *testing.T) {
	h := New(nil, Options{})
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for _, c := range []string{"%%%", "abc", enc("lot|1"), enc("event|1"), enc("event|x|1"), enc("event|0|1"), enc("event|1|a\x00"), enc("event|1|")} {
		if _, err := parseEventCursor(c); err == nil {
			t.Errorf("event cursor %q accepted", c)
		}
	}
	for _, c := range []string{"!", enc("event|1|2"), enc("lot|0"), enc("lot|-1"), enc("lot|x"), enc("lot|1|2")} {
		if _, err := parseLotCursor(c); err == nil {
			t.Errorf("lot cursor %q accepted", c)
		}
	}
	for _, path := range []string{"/v2/activity?cursor=abc", "/v2/lots?cursor=abc", "/v2/lots?limit=0", "/v2/activity?limit=201"} {
		if w := serve(h, path); w.Code != 400 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}

func serve(s *Server, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func TestMetricsUseRoutePatterns(t *testing.T) {
	_, st := setup(t)
	s := New(st, Options{Metrics: metrics.New(st, nil)})
	h := s.Handler()
	for _, p := range []string{"/v1/lots/1", "/v1/lots/2", "/made/up", "/made/up/too"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", p, nil))
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	body := w.Body.String()
	if !strings.Contains(body, `route="/v1/lots/{id}"`) || !strings.Contains(body, `tillcredit_events_stored{name="redeemed"}`) {
		t.Fatalf("missing series:\n%s", body)
	}
	if strings.Contains(body, "/v1/lots/1") || strings.Contains(body, "made") {
		t.Fatal("a raw path became a label")
	}
}
