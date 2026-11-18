// Tick receipts (SPEC docs/OP-CHANNEL-SPEC.md §6 — operator surface).
//
// A receipt answers "what did tick N close?" with the store's own
// arithmetic. It is not derivable after the fact: expiry and pruning
// rewrite the very records they closed (TOMBSTONED, schedules woken),
// so the operator channel would have to guess. Instead the tick
// writes its explanation when it writes its effects.
//
// Layout: `M/receipt/<tick>` → JSON, zero-padded 20-digit tick so
// lexicographic key order is numeric order (reverse iteration is
// newest-first without an index). The receipt joins the tick's
// high-water mark in ONE badger transaction and the caller's Sync
// covers both: a crash before Sync loses effects and receipt
// together, never one without the other (frozen ack rule).
//
// Additive concrete methods on *Store only — the TruthStore interface
// is P0-closed and stays untouched. Single-writer: writes hold mu
// like the rest of store.go.
package truth

import (
	"encoding/binary"
	"encoding/json"
	"fmt"

	badger "github.com/dgraph-io/badger/v4"

	"engram/internal/rpc"
)

const (
	// receiptPrefix is the meta-lane prefix for receipts.
	receiptPrefix = "receipt/"
	// receiptTickWidth fixes the key width so key order == tick order.
	receiptTickWidth = 20
	// DefaultReceipts is the newest-first window a bare request gets.
	DefaultReceipts = 20
	// MaxReceipts bounds one receipts query (SPEC §3.3).
	MaxReceipts = 200
)

// Receipt is one tick's txn-close record: what it closed, what it
// synthesized, and the counts the tick reported. JSON tags are the
// operator channel's wire shape.
type Receipt struct {
	Tick        int64          `json:"tick"`
	AtUnixMS    int64          `json:"at_unix_ms"`
	Closed      []string       `json:"closed"`
	Synthesized []string       `json:"synthesized"`
	Counts      map[string]int `json:"counts"`
}

// corruptReceipt reports a malformed receipt value fail-closed.
func corruptReceipt() error {
	return rpc.E(rpc.CodeCorruptIndex, "truth: malformed tick receipt")
}

// invalidReceipt reports a receipt that cannot belong to the tick it
// claims: caller bug, never silent state.
func invalidReceipt(msg string) error {
	return rpc.E(rpc.CodeInvalidRecord, "truth: "+msg)
}

func receiptPrefixBytes() []byte {
	return append([]byte{prefixMeta}, receiptPrefix...)
}

// receiptKey is the M/receipt/<tick> key.
func receiptKey(tick int64) []byte {
	k := append([]byte{prefixMeta}, receiptPrefix...)
	return append(k, fmt.Sprintf("%0*d", receiptTickWidth, tick)...)
}

// CommitTickWithReceipt records the tick's high-water mark and its
// receipt in one transaction. Monotonicity is enforced once, on the
// mark: tick <= last is a caller bug and writes nothing — no receipt
// without a tick.
func (s *Store) CommitTickWithReceipt(tick int64, r Receipt) error {
	if tick < 0 {
		return invalidTick()
	}
	if r.Tick != tick {
		return invalidReceipt("receipt tick must equal the committed tick")
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return invalidReceipt("receipt does not encode: " + err.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	last, err := s.lastTickLocked()
	if err != nil {
		return err
	}
	if tick <= last {
		return invalidTick()
	}
	val := binary.BigEndian.AppendUint64(nil, uint64(tick))
	return s.db.Update(func(txn *badger.Txn) error {
		if err := txn.Set(tickKey(), val); err != nil {
			return err
		}
		return txn.Set(receiptKey(tick), raw)
	})
}

// LastReceipts returns up to limit receipts, newest first. limit <= 0
// gets DefaultReceipts; anything above MaxReceipts is clamped — a
// bounded read is the contract, never an unbounded scan.
func (s *Store) LastReceipts(limit int) ([]Receipt, error) {
	if limit <= 0 {
		limit = DefaultReceipts
	}
	if limit > MaxReceipts {
		limit = MaxReceipts
	}
	prefix := receiptPrefixBytes()
	out := make([]Receipt, 0, limit)
	err := s.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.Prefix = prefix
		opts.Reverse = true
		it := txn.NewIterator(opts)
		defer it.Close()
		// Reverse+Prefix: Rewind() lands at the range's last key in
		// Badger's contract, but seeking explicitly past the prefix is
		// unambiguous across versions.
		for it.Seek(append(append([]byte(nil), prefix...), 0xFF)); it.ValidForPrefix(prefix); it.Next() {
			if len(out) == limit {
				return nil
			}
			var raw []byte
			if err := it.Item().Value(func(val []byte) error {
				raw = append([]byte(nil), val...)
				return nil
			}); err != nil {
				return err
			}
			var r Receipt
			if err := json.Unmarshal(raw, &r); err != nil {
				return corruptReceipt()
			}
			out = append(out, r)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
