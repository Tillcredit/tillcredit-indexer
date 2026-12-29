// Package events turns raw getEvents results into validated TillCredit events.
package events

import (
	"fmt"
	"math/big"
	"time"

	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"

	"github.com/Tillcredit/tillcredit-indexer/internal/scval"
)

// Event is one decoded contract event. Topics[0] is the event name; the rest are the
// `#[topic]` fields in declaration order. Data holds the remaining fields by name.
type Event struct {
	ID         string
	Ledger     int64
	ClosedAt   time.Time
	TxHash     string
	ContractID string
	Name       string
	Topics     []any
	Data       map[string]any
}

// shape lists the topic fields (after the name) and data keys each event must carry.
type shape struct {
	topics []string
	data   []string
}

// Shapes mirrors the #[contractevent] structs in tillcredit-contracts.
var Shapes = map[string]shape{
	"deposited":         {[]string{"funder"}, []string{"amount", "shares"}},
	"withdrawn":         {[]string{"funder"}, []string{"amount", "shares"}},
	"disbursed":         {[]string{"dealer"}, []string{"amount"}},
	"repaid":            {nil, []string{"principal", "interest"}},
	"loss_recorded":     {nil, []string{"principal"}},
	"dealer_approved":   {[]string{"dealer"}, nil},
	"dealer_revoked":    {[]string{"dealer"}, nil},
	"credit_opened":     {[]string{"farmer"}, []string{"limit", "interest_bps", "expires_at"}},
	"redeemed":          {[]string{"farmer", "dealer"}, []string{"amount", "fee", "invoice"}},
	"repayment_applied": {[]string{"farmer"}, []string{"principal", "interest"}},
	"written_off":       {[]string{"farmer"}, []string{"principal", "interest"}},
	"lot_created":       {[]string{"lot_id", "buyer"}, []string{"crop", "price_per_kg"}},
	"delivery_recorded": {[]string{"lot_id", "farmer"}, []string{"kg"}},
	"lot_paid":          {[]string{"lot_id"}, []string{"buyer", "total"}},
	"farmer_paid":       {[]string{"lot_id", "farmer"}, []string{"gross", "levy", "repaid", "paid"}},
	"lot_settled":       {[]string{"lot_id"}, []string{"levy_total"}},
	"lot_cancelled":     {[]string{"lot_id"}, nil},

	// Contracts v0.2.0.
	"direct_repayment": {[]string{"farmer", "payer"}, []string{"amount"}},
	"payout_held":      {[]string{"lot_id", "account"}, []string{"amount"}},
	"payout_claimed":   {[]string{"account"}, []string{"amount"}},

	// Contracts v0.3.0.
	"withdrawal_queued":   {[]string{"id", "funder"}, []string{"shares"}},
	"withdrawal_filled":   {[]string{"id", "funder"}, []string{"amount", "shares", "shares_left"}},
	"withdrawal_returned": {[]string{"id", "funder"}, []string{"shares"}},
	"operator_changed":    {[]string{"operator"}, nil},

	// Contracts v0.4.0.
	"dealer_proposed":     {[]string{"dealer"}, nil},
	"guardian_proposed":   {[]string{"guardian"}, nil},
	"guardian_changed":    {[]string{"guardian"}, nil},
	"limits_proposed":     {nil, []string{"max_line", "max_dealer_window"}},
	"limits_changed":      {nil, []string{"max_line", "max_dealer_window"}},
	"due_extended":        {[]string{"farmer"}, []string{"due_at"}},
	"repaid_late":         {[]string{"farmer"}, []string{"due_at"}},
	"reserve_added":       {[]string{"from"}, []string{"amount"}},
	"reserve_removed":     {[]string{"to"}, []string{"amount"}},
	"reserve_used":        {nil, []string{"amount"}},
	"min_reserve_changed": {nil, []string{"bps"}},
	"delivery_corrected":  {[]string{"lot_id", "farmer"}, []string{"old_kg", "new_kg"}},
	"delivery_signed":     {[]string{"lot_id", "farmer"}, []string{"kg", "recorded_kg"}},

	// Governance events, emitted by all three contracts.
	"admin_proposed":    {[]string{"new_admin"}, nil},
	"admin_changed":     {[]string{"new_admin"}, nil},
	"pause_changed":     {nil, []string{"paused"}},
	"upgrade_scheduled": {nil, []string{"wasm_hash", "ready_at"}},
	"upgrade_cancelled": {nil, []string{"wasm_hash"}},
	"upgraded":          {nil, []string{"wasm_hash"}},
}

// Decode validates and decodes one RPC event. Unknown event names return ok=false with no
// error so the ingester can skip events it does not project (e.g. from future versions).
func Decode(e protocol.EventInfo) (ev Event, ok bool, err error) {
	if len(e.TopicXDR) == 0 {
		return Event{}, false, nil
	}
	topics := make([]any, 0, len(e.TopicXDR))
	for i, t := range e.TopicXDR {
		v, err := scval.DecodeBase64(t)
		if err != nil {
			return Event{}, false, fmt.Errorf("event %s topic %d: %w", e.ID, i, err)
		}
		topics = append(topics, v)
	}
	name, isStr := topics[0].(string)
	if !isStr {
		return Event{}, false, nil
	}
	sh, known := Shapes[name]
	if !known {
		return Event{}, false, nil
	}
	if len(topics) != 1+len(sh.topics) {
		return Event{}, false, fmt.Errorf("event %s %s: want %d topics, got %d", e.ID, name, 1+len(sh.topics), len(topics))
	}

	data := map[string]any{}
	if e.ValueXDR != "" {
		v, err := scval.DecodeBase64(e.ValueXDR)
		if err != nil {
			return Event{}, false, fmt.Errorf("event %s value: %w", e.ID, err)
		}
		if v != nil {
			m, isMap := v.(map[string]any)
			if !isMap {
				return Event{}, false, fmt.Errorf("event %s %s: data is %T, want map", e.ID, name, v)
			}
			data = m
		}
	}
	for _, k := range sh.data {
		if _, has := data[k]; !has {
			return Event{}, false, fmt.Errorf("event %s %s: missing data field %q", e.ID, name, k)
		}
	}

	closed, err := time.Parse(time.RFC3339, e.LedgerClosedAt)
	if err != nil {
		return Event{}, false, fmt.Errorf("event %s closed at %q: %w", e.ID, e.LedgerClosedAt, err)
	}
	return Event{
		ID:         e.ID,
		Ledger:     int64(e.Ledger),
		ClosedAt:   closed.UTC(),
		TxHash:     e.TransactionHash,
		ContractID: e.ContractID,
		Name:       name,
		Topics:     topics,
		Data:       data,
	}, true, nil
}

// Topic returns topic field i (0 = first field after the name) as a string.
func (e Event) Topic(i int) string {
	if i+1 >= len(e.Topics) {
		return ""
	}
	s, _ := e.Topics[i+1].(string)
	return s
}

// TopicInt returns a numeric topic (u64 ids arrive as decimal strings).
func (e Event) TopicInt(i int) (int64, error) {
	n, ok := new(big.Int).SetString(e.Topic(i), 10)
	if !ok || !n.IsInt64() {
		return 0, fmt.Errorf("event %s topic %d: not an integer", e.ID, i)
	}
	return n.Int64(), nil
}

// Amount returns an integer data field as a big.Int (i128/u64 arrive as decimal strings).
func (e Event) Amount(key string) (*big.Int, error) {
	switch v := e.Data[key].(type) {
	case string:
		n, ok := new(big.Int).SetString(v, 10)
		if !ok {
			return nil, fmt.Errorf("event %s %s: %q is not an integer", e.ID, key, v)
		}
		return n, nil
	case uint32:
		return big.NewInt(int64(v)), nil
	default:
		return nil, fmt.Errorf("event %s %s: unexpected type %T", e.ID, key, v)
	}
}

// Str returns a string data field.
func (e Event) Str(key string) string {
	s, _ := e.Data[key].(string)
	return s
}

// Check reports whether the event has the topics and data its shape requires.
func (e Event) Check() error {
	sh, ok := Shapes[e.Name]
	if !ok {
		return fmt.Errorf("event %s: unknown name %q", e.ID, e.Name)
	}
	if len(e.Topics) != 1+len(sh.topics) {
		return fmt.Errorf("event %s %s: want %d topics, got %d", e.ID, e.Name, 1+len(sh.topics), len(e.Topics))
	}
	for _, k := range sh.data {
		if _, has := e.Data[k]; !has {
			return fmt.Errorf("event %s %s: missing data field %q", e.ID, e.Name, k)
		}
	}
	return nil
}
