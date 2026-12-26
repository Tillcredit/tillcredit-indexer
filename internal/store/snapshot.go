package store

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/Tillcredit/tillcredit-indexer/internal/events"
)

// A snapshot is JSON Lines: one header, then every event in chain order. It holds only public
// chain data. Loading one into an empty database rebuilds history that public RPC servers have
// already dropped.

const (
	snapshotVersion = 1
	importBatch     = 500
	maxLine         = 1 << 20
)

type snapshotHeader struct {
	Version    int      `json:"version"`
	Contracts  []string `json:"contracts"`
	LastLedger int64    `json:"last_ledger"`
	Events     int64    `json:"events"`
	// Skipped carries the source's known gap along, so a copy cannot look more complete.
	Skipped int64 `json:"skipped_ledgers"`
}

// Export writes a snapshot of every event, read from one consistent view of the database.
func (s *Store) Export(ctx context.Context, w io.Writer, contracts []string) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		h := snapshotHeader{Version: snapshotVersion, Contracts: contracts}
		err := tx.QueryRow(ctx, `SELECT last_ledger, skipped_ledgers, (SELECT count(*) FROM events) FROM ingest_state WHERE id = 1`).
			Scan(&h.LastLedger, &h.Skipped, &h.Events)
		if err != nil {
			return fmt.Errorf("export header: %w", err)
		}
		enc := json.NewEncoder(w)
		if err := enc.Encode(h); err != nil {
			return fmt.Errorf("export: %w", err)
		}
		// Event ids are zero-padded, so text order is chain order.
		rows, err := tx.Query(ctx, `SELECT id, name, contract_id, ledger, closed_at, tx_hash, topics, data FROM events ORDER BY id COLLATE "C"`)
		if err != nil {
			return fmt.Errorf("export: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var a Activity
			if err := rows.Scan(&a.ID, &a.Name, &a.ContractID, &a.Ledger, &a.ClosedAt, &a.TxHash, &a.Topics, &a.Data); err != nil {
				return fmt.Errorf("export: %w", err)
			}
			if err := enc.Encode(a); err != nil {
				return fmt.Errorf("export: %w", err)
			}
		}
		return rows.Err()
	})
}

// Import loads a snapshot of the same contracts. The read position is saved only with the last
// events, so an interrupted import is simply run again. Returns how many events were new.
func (s *Store) Import(ctx context.Context, r io.Reader, contracts []string) (int, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), maxLine)
	var h snapshotHeader
	if !sc.Scan() {
		return 0, errors.Join(errors.New("snapshot is empty"), sc.Err())
	}
	if err := json.Unmarshal(sc.Bytes(), &h); err != nil {
		return 0, fmt.Errorf("snapshot header: %w", err)
	}
	if h.Version != snapshotVersion {
		return 0, fmt.Errorf("snapshot version %d is not supported", h.Version)
	}
	if !slices.Equal(h.Contracts, contracts) {
		return 0, errors.New("snapshot belongs to other contracts")
	}

	var seen int64
	added := 0
	batch := make([]events.Event, 0, importBatch)
	flush := func(ledger int64) error {
		n, err := s.ApplyPage(ctx, batch, "", ledger)
		added += n
		batch = batch[:0]
		return err
	}
	for sc.Scan() {
		ev, err := parseSnapshotEvent(sc.Bytes())
		if err != nil {
			return added, fmt.Errorf("snapshot event %d: %w", seen+1, err)
		}
		if !slices.Contains(contracts, ev.ContractID) {
			return added, fmt.Errorf("snapshot event %s is from another contract", ev.ID)
		}
		seen++
		if batch = append(batch, ev); len(batch) == importBatch {
			if err := flush(0); err != nil {
				return added, err
			}
		}
	}
	if err := sc.Err(); err != nil {
		return added, fmt.Errorf("read snapshot: %w", err)
	}
	if seen != h.Events {
		return added, fmt.Errorf("snapshot is cut short: %d of %d events", seen, h.Events)
	}
	if err := flush(h.LastLedger); err != nil {
		return added, err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE ingest_state SET skipped_ledgers = GREATEST(skipped_ledgers, $1) WHERE id = 1`, h.Skipped); err != nil {
		return added, fmt.Errorf("save gap: %w", err)
	}
	return added, nil
}

func parseSnapshotEvent(line []byte) (events.Event, error) {
	var a Activity
	if err := json.Unmarshal(line, &a); err != nil {
		return events.Event{}, err
	}
	ev := events.Event{ID: a.ID, Name: a.Name, ContractID: a.ContractID, Ledger: a.Ledger, ClosedAt: a.ClosedAt, TxHash: a.TxHash}
	if err := json.Unmarshal(a.Topics, &ev.Topics); err != nil {
		return ev, fmt.Errorf("topics: %w", err)
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(a.Data, &data); err != nil {
		return ev, fmt.Errorf("data: %w", err)
	}
	ev.Data = make(map[string]any, len(data))
	for k, raw := range data {
		// u32 fields are the only JSON numbers; the decoder gives them as uint32.
		if n, err := strconv.ParseUint(string(raw), 10, 32); err == nil {
			ev.Data[k] = uint32(n)
			continue
		}
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return ev, fmt.Errorf("data %s: %w", k, err)
		}
		ev.Data[k] = v
	}
	if err := ev.Check(); err != nil {
		return ev, err
	}
	return ev, nil
}
