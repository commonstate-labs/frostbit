package statedb

import (
	"fmt"
	"testing"
)

func TestAppliedBlockIDsRange(t *testing.T) {
	s, err := New(testPebbleConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	for h := uint64(1); h <= 150; h++ {
		if h == 77 || h == 120 {
			continue                         
		}
		if err := s.ApplyAccountUpdateWithOptions(h, ApplyOptions{
			BlockID: fmt.Sprintf("blk-%d", h),
		}); err != nil {
			t.Fatalf("apply height %d: %v", h, err)
		}
	}

	got, err := s.AppliedBlockIDs(51, 150)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 98 {
		t.Fatalf("got %d entries, want 98", len(got))
	}
	if _, ok := got[77]; ok {
		t.Fatal("gap height 77 should not be present")
	}
	if _, ok := got[50]; ok {
		t.Fatal("out-of-range height 50 should not be present")
	}
	if got[51] != "blk-51" || got[150] != "blk-150" {
		t.Fatalf("boundary mismatch: 51=%q 150=%q", got[51], got[150])
	}

	single, err := s.AppliedBlockIDs(1, 1)
	if err != nil || len(single) != 1 || single[1] != "blk-1" {
		t.Fatalf("single range got=%v err=%v", single, err)
	}

	fromZero, err := s.AppliedBlockIDs(0, 3)
	if err != nil || len(fromZero) != 3 || fromZero[1] != "blk-1" || fromZero[3] != "blk-3" {
		t.Fatalf("fromZero got=%v err=%v", fromZero, err)
	}

	empty, err := s.AppliedBlockIDs(100, 99)
	if err != nil || len(empty) != 0 {
		t.Fatalf("inverted range got=%v err=%v", empty, err)
	}
}
