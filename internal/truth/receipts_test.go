package truth

// Tick receipts (SPEC docs/OP-CHANNEL-SPEC.md §6): the explanation is
// written with the tick's effects, in one transaction, and read back
// newest-first under a bound. These tests pin the durability contract
// (no receipt without a tick, no tick without its receipt) and the
// fail-closed decode.

import (
	"reflect"
	"testing"

	badger "github.com/dgraph-io/badger/v4"
)

func sampleReceipt(tick int64) Receipt {
	return Receipt{
		Tick:        tick,
		AtUnixMS:    1700000000000 + tick,
		Closed:      []string{"c1", "c2"},
		Synthesized: []string{"s1"},
		Counts:      map[string]int{"expired": 1, "retired": 1, "consolidated": 1},
	}
}

// TestReceipt_CommitAndRead pins the round trip: the receipt a tick
// writes is exactly the receipt an operator reads.
func TestReceipt_CommitAndRead(t *testing.T) {
	s := openTickTest(t)
	r := sampleReceipt(0)
	if err := s.CommitTickWithReceipt(0, r); err != nil {
		t.Fatalf("commit: %v", err)
	}
	last, err := s.LastTick()
	if err != nil || last != 0 {
		t.Fatalf("LastTick = %d err=%v, want 0", last, err)
	}
	got, err := s.LastReceipts(0)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], r) {
		t.Fatalf("receipt round trip: got %+v, want %+v", got, r)
	}
}

// TestReceipt_NewestFirstAndClamp pins the read shape: descending tick
// order and the bounded window (SPEC §3.2).
func TestReceipt_NewestFirstAndClamp(t *testing.T) {
	s := openTickTest(t)
	for tick := int64(0); tick < 5; tick++ {
		if err := s.CommitTickWithReceipt(tick, sampleReceipt(tick)); err != nil {
			t.Fatalf("commit %d: %v", tick, err)
		}
	}
	got, err := s.LastReceipts(2)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(got) != 2 || got[0].Tick != 4 || got[1].Tick != 3 {
		t.Fatalf("want ticks [4 3], got %+v", got)
	}
	all, err := s.LastReceipts(0)
	if err != nil || len(all) != 5 || all[0].Tick != 4 || all[4].Tick != 0 {
		t.Fatalf("default window must return all five newest-first, got %+v err=%v", all, err)
	}
}

// TestReceipt_NoReceiptWithoutTick pins atomicity at the API: a
// rejected commit (wrong tick, non-monotonic) writes neither the mark
// nor a receipt.
func TestReceipt_NoReceiptWithoutTick(t *testing.T) {
	s := openTickTest(t)
	if err := s.CommitTickWithReceipt(0, sampleReceipt(1)); err == nil {
		t.Fatal("receipt tick mismatch must be rejected")
	}
	if last, _ := s.LastTick(); last != -1 {
		t.Fatalf("rejected commit must not write the mark, got %d", last)
	}
	if got, _ := s.LastReceipts(0); len(got) != 0 {
		t.Fatalf("rejected commit must not write a receipt, got %+v", got)
	}
	if err := s.CommitTickWithReceipt(0, sampleReceipt(0)); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if err := s.CommitTickWithReceipt(0, sampleReceipt(0)); err == nil {
		t.Fatal("non-monotonic tick must be rejected")
	}
	if got, _ := s.LastReceipts(0); len(got) != 1 {
		t.Fatalf("rejected re-commit must not append a receipt, got %+v", got)
	}
}

// TestReceipt_PlainCommitWritesNone pins the older writer: a bare
// CommitTick (tests, repair paths) must not fabricate a receipt.
func TestReceipt_PlainCommitWritesNone(t *testing.T) {
	s := openTickTest(t)
	if err := s.CommitTick(3); err != nil {
		t.Fatalf("commit tick: %v", err)
	}
	if got, err := s.LastReceipts(0); err != nil || len(got) != 0 {
		t.Fatalf("bare CommitTick wrote a receipt: %+v err=%v", got, err)
	}
}

// TestReceipt_CorruptFailsClosed pins the decode: a malformed value is
// corruption, never a zero-valued receipt.
func TestReceipt_CorruptFailsClosed(t *testing.T) {
	s := openTickTest(t)
	if err := s.db.Update(func(txn *badger.Txn) error {
		return txn.Set(receiptKey(7), []byte("{not json"))
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, err := s.LastReceipts(0); err == nil {
		t.Fatal("malformed receipt must error")
	}
}
