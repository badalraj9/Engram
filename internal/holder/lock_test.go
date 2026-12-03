package holder

import "testing"

// TestLock_Exclusive pins the single-holder rule: a second Acquire
// fails while the first is held, and succeeds after release.
func TestLock_Exclusive(t *testing.T) {
	dir := t.TempDir()
	l1, ok, err := Acquire(dir)
	if err != nil || !ok {
		t.Fatalf("first acquire: ok=%v err=%v", ok, err)
	}
	l2, ok, err := Acquire(dir)
	if err != nil {
		t.Fatalf("second acquire: %v", err)
	}
	if ok {
		t.Fatal("second acquire must fail while the first is held")
	}
	if l2 != nil {
		t.Fatal("a failed acquire must not return a lock")
	}
	if err := l1.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	l3, ok, err := Acquire(dir)
	if err != nil || !ok {
		t.Fatalf("re-acquire after close: ok=%v err=%v", ok, err)
	}
	_ = l3.Close()
}
