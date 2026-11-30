package consensus

import (
	"crypto/sha256"
	"dex/liveness"
	"dex/protocol"
	"dex/types"
	"encoding/binary"
	"fmt"
	"testing"
	"time"
)

                                                                             
                                                                            
                                                                               
func TestWeightedSamplingScalePerformance(t *testing.T) {
	for _, n := range []int{20, 255, 256, 257, 10000} {
		t.Run(fmt.Sprintf("N=%d", n), func(t *testing.T) {
			tr := liveness.NewTracker(liveness.DefaultConfig())
			for i := 0; i < n; i++ {
				stake := protocol.MinMinerStakeRaw
				if i < 7 {
					stake = 10 * protocol.MinMinerStakeRaw
				}
				if _, err := tr.RegisterMinerAtHeight(nil, fmt.Sprintf("0x%040x", i+1), stake, 0); err != nil {
					t.Fatal(err)
				}
			}
			snap := tr.GetConsensusVoterSnapshotWithWeights()
			selfID := types.NodeID(fmt.Sprintf("0x%040x", 1))
			const polls = 2000
			var seedBuf [8]byte
			start := time.Now()
			for r := uint64(0); r < polls; r++ {
				binary.BigEndian.PutUint64(seedBuf[:], r)
				seed := sha256.Sum256(seedBuf[:])
				got := BuildWeightedReplacementSample(snap, selfID, 15, seed[:])
				sum := 0
				for _, s := range got {
					if s.Value == selfID {
						t.Fatal("sampled self")
					}
					sum += s.Weight
				}
				if sum != 15 {
					t.Fatalf("slot sum=%d want 15", sum)
				}
			}
			dur := time.Since(start)
			usPerPoll := float64(dur.Microseconds()) / polls
			if usPerPoll > 250 {
				t.Fatalf("N=%d weighted sample too slow: %.2fus/poll (>250us)", n, usPerPoll)
			}
			t.Logf("N=%d totalWeight=%d 2000xSample15=%s (%.2fus/poll)", n, snap.TotalWeight, dur, usPerPoll)
		})
	}
}
