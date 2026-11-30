package liveness

import (
	"fmt"
	"runtime"
	"slices"
	"testing"
	"time"

	"dex/interfaces"
	"dex/protocol"
)

func reportSource(height uint64, seq uint32) interfaces.LivenessObservationSource {
	return interfaces.LivenessObservationSource{Height: height, SeqID: seq}
}

func assertFreshReporterBatch(t *testing.T, reporter *LocalReporter, height uint64, wantSampled, wantOffline, wantOnline []uint32) {
	t.Helper()
	sampled, offline, online := reporter.GetLivenessReportsAt(height)
	assertReporterOnlineBatch(t, sampled, offline, online)
	if !slices.Equal(sampled, wantSampled) || !slices.Equal(offline, wantOffline) || !slices.Equal(online, wantOnline) {
		t.Fatalf("height=%d reports sampled=%v offline=%v online=%v; want sampled=%v offline=%v online=%v", height, sampled, offline, online, wantSampled, wantOffline, wantOnline)
	}
}

func TestReporterFreshnessLatestSourceWins(t *testing.T) {
	for _, test := range []struct {
		name         string
		old, current interfaces.LivenessObservationSource
		unknown      bool
	}{
		{"new_height_offline", reportSource(9, 1000), reportSource(10, 0), false},
		{"new_sequence_offline", reportSource(10, 5), reportSource(10, 6), false},
		{"new_height_unknown", reportSource(9, 1000), reportSource(10, 0), true},
		{"new_sequence_unknown", reportSource(10, 5), reportSource(10, 6), true},
	} {
		t.Run(test.name, func(t *testing.T) {
			reporter, _, addresses := newReporterOnlineFixture(1)
			reporter.ReportLivenessAt(test.old, addresses, nil, addresses)
			var offline []string
			if !test.unknown {
				offline = addresses
			}
			reporter.ReportLivenessAt(test.current, addresses, offline, nil)
			                                                                     
			reporter.ReportLivenessAt(test.old, addresses, nil, addresses)
			var wantOffline []uint32
			if !test.unknown {
				wantOffline = []uint32{0}
			}
			assertFreshReporterBatch(t, reporter, 10, []uint32{0}, wantOffline, nil)
		})
	}
}

func TestReporterFreshnessSameSourceOnlinePriority(t *testing.T) {
	for _, onlineFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("online_first=%v", onlineFirst), func(t *testing.T) {
			reporter, _, addresses := newReporterOnlineFixture(1)
			source := reportSource(10, 7)
			if onlineFirst {
				reporter.ReportLivenessAt(source, addresses, nil, addresses)
				reporter.ReportLivenessAt(source, addresses, addresses, nil)
			} else {
				reporter.ReportLivenessAt(source, addresses, addresses, nil)
				reporter.ReportLivenessAt(source, addresses, nil, addresses)
			}
			reporter.ReportLivenessAt(source, addresses, nil, nil)
			assertFreshReporterBatch(t, reporter, 10, []uint32{0}, nil, []uint32{0})
		})
	}
	                                                                      
	reporter, _, addresses := newReporterOnlineFixture(1)
	reporter.ReportLivenessAt(reportSource(10, 8), addresses, nil, nil)
	reporter.ReportLivenessAt(reportSource(10, 8), nil, addresses, nil)
	assertFreshReporterBatch(t, reporter, 10, []uint32{0}, []uint32{0}, nil)
}

func TestReporterFreshnessHeightWindowAndFuture(t *testing.T) {
	reporter, _, addresses := newReporterOnlineFixture(4)
	for index, height := range []uint64{98, 99, 100, 101} {
		reporter.ReportLivenessAt(reportSource(height, 1), nil, nil, addresses[index:index+1])
	}
	assertFreshReporterBatch(t, reporter, 100, []uint32{1, 2}, nil, []uint32{1, 2})
	assertFreshReporterBatch(t, reporter, 100, nil, nil, nil)
	assertFreshReporterBatch(t, reporter, 101, []uint32{3}, nil, []uint32{3})
	assertFreshReporterBatch(t, reporter, 101, nil, nil, nil)
	assertFreshReporterBatch(t, reporter, 103, nil, nil, nil)
	if len(reporter.pending) != 0 {
		t.Fatalf("expired publication watermarks retained: %d", len(reporter.pending))
	}
}

func TestReporterFreshnessZeroAndJumpHeight(t *testing.T) {
	reporter, _, addresses := newReporterOnlineFixture(3)
	reporter.ReportLivenessAt(reportSource(0, 0), nil, nil, addresses[:1])
	reporter.ReportLivenessAt(reportSource(1, 0), nil, nil, addresses[1:2])
	reporter.ReportLivenessAt(reportSource(100, 0), nil, nil, addresses[2:])
	assertFreshReporterBatch(t, reporter, 0, []uint32{0}, nil, []uint32{0})
	assertFreshReporterBatch(t, reporter, 1, []uint32{1}, nil, []uint32{1})
	assertFreshReporterBatch(t, reporter, 200, nil, nil, nil)
	if len(reporter.pending) != 0 {
		t.Fatal("height jump retained stale entries")
	}
	                                                                    
	reporter.ReportLivenessAt(reportSource(0, 100), nil, nil, addresses[:1])
	reporter.ReportLivenessAt(reportSource(100, 100), nil, nil, addresses[2:])
	assertFreshReporterBatch(t, reporter, 200, nil, nil, nil)
}

func TestReporterFreshnessBackwardDrainDoesNotLowerExpiryFloor(t *testing.T) {
	reporter, _, addresses := newReporterOnlineFixture(2)
	reporter.ReportLivenessAt(reportSource(101, 1), nil, nil, addresses[1:])
	assertFreshReporterBatch(t, reporter, 100, nil, nil, nil)
	assertFreshReporterBatch(t, reporter, 50, nil, nil, nil)
	                                                                      
	                                                                        
	reporter.ReportLivenessAt(reportSource(98, 1), nil, nil, addresses[:1])
	assertFreshReporterBatch(t, reporter, 99, nil, nil, nil)
	assertFreshReporterBatch(t, reporter, 101, []uint32{1}, nil, []uint32{1})
}

func TestReporterFreshnessFutureEntriesDoNotConsumeFreshQuota(t *testing.T) {
	const futureCount = protocol.MaxLivenessReportsPerBlock + 1
	reporter, _, addresses := newReporterOnlineFixture(futureCount + 3)
	                                                                        
	                                                                        
	reporter.ReportLivenessAt(reportSource(101, 1), nil, nil, addresses[:futureCount])
	reporter.ReportLivenessAt(reportSource(100, 1), nil, nil, addresses[futureCount:])
	fresh := []uint32{futureCount, futureCount + 1, futureCount + 2}
	assertFreshReporterBatch(t, reporter, 100, fresh, nil, fresh)
	firstFuture := make([]uint32, protocol.MaxLivenessReportsPerBlock)
	for i := range firstFuture {
		firstFuture[i] = uint32(i)
	}
	assertFreshReporterBatch(t, reporter, 101, firstFuture, nil, firstFuture)
	lastFuture := []uint32{futureCount - 1}
	assertFreshReporterBatch(t, reporter, 101, lastFuture, nil, lastFuture)
}

func TestReporterFreshnessDrainedWatermarkAndPositiveUpgrade(t *testing.T) {
	reporter, _, addresses := newReporterOnlineFixture(1)
	source := reportSource(10, 7)
	reporter.ReportLivenessAt(source, addresses, addresses, nil)
	assertFreshReporterBatch(t, reporter, 10, []uint32{0}, []uint32{0}, nil)
	                                                                              
	reporter.ReportLivenessAt(source, addresses, addresses, nil)
	reporter.ReportLivenessAt(source, addresses, nil, nil)
	reporter.ReportLivenessAt(reportSource(10, 6), addresses, nil, addresses)
	assertFreshReporterBatch(t, reporter, 11, nil, nil, nil)
	                                                                          
	                                                       
	reporter.ReportLivenessAt(source, addresses, nil, addresses)
	assertFreshReporterBatch(t, reporter, 11, []uint32{0}, nil, []uint32{0})
	reporter.ReportLivenessAt(source, addresses, nil, addresses)
	reporter.ReportLivenessAt(source, addresses, addresses, nil)
	assertFreshReporterBatch(t, reporter, 11, nil, nil, nil)
	assertFreshReporterBatch(t, reporter, 12, nil, nil, nil)
	for i := 0; i < 1000; i++ {
		reporter.ReportLivenessAt(source, addresses, nil, addresses)
	}
	if len(reporter.pending) != 0 {
		t.Fatal("expired callbacks rebuilt pending work after watermark collection")
	}
	assertFreshReporterBatch(t, reporter, 12, nil, nil, nil)
}

func TestReporterFreshnessDrainedUnknownCannotBecomeLateTimeout(t *testing.T) {
	reporter, _, addresses := newReporterOnlineFixture(1)
	source := reportSource(10, 1)
	reporter.ReportLivenessAt(source, addresses, nil, nil)
	assertFreshReporterBatch(t, reporter, 10, []uint32{0}, nil, nil)
	reporter.ReportLivenessAt(source, addresses, addresses, nil)
	assertFreshReporterBatch(t, reporter, 10, nil, nil, nil)
	reporter.ReportLivenessAt(source, addresses, nil, addresses)
	assertFreshReporterBatch(t, reporter, 10, []uint32{0}, nil, []uint32{0})
}

func TestReporterFreshnessLegacyInputIsNotFreshEvidence(t *testing.T) {
	reporter, _, addresses := newReporterOnlineFixture(2)
	reporter.ReportLivenessWithOnline(addresses[:1], nil, addresses[:1])
	reporter.ReportLivenessAt(reportSource(0, 0), addresses[1:], nil, addresses[1:])
	assertFreshReporterBatch(t, reporter, 0, []uint32{1}, nil, []uint32{1})
	assertFreshReporterBatch(t, reporter, 1, nil, nil, nil)
}

func TestReporterFreshnessUndeliveredProbeInvalidatesOldEvidence(t *testing.T) {
	reporter, _, addresses := newReporterOnlineFixture(1)
	old, current := reportSource(10, 1), reportSource(10, 2)
	reporter.ReportLivenessAt(old, addresses, nil, addresses)
	                                                                        
	                                                                       
	reporter.InvalidateLivenessAt(current, addresses)
	reporter.ReportLivenessAt(old, addresses, nil, addresses)
	assertFreshReporterBatch(t, reporter, 10, nil, nil, nil)
	                                                                        
	reporter.ReportLivenessAt(current, addresses, nil, addresses)
	assertFreshReporterBatch(t, reporter, 10, []uint32{0}, nil, []uint32{0})
	reporter.InvalidateLivenessAt(current, addresses)
	assertFreshReporterBatch(t, reporter, 10, nil, nil, nil)
}

func TestReporterFreshnessSameSourceInvalidationPreservesOnline(t *testing.T) {
	reporter, _, addresses := newReporterOnlineFixture(2)
	source := reportSource(20, 3)
	reporter.ReportLivenessAt(source, addresses[:1], nil, addresses[:1])
	reporter.InvalidateLivenessAt(source, addresses)
	assertFreshReporterBatch(t, reporter, 20, []uint32{0}, nil, []uint32{0})
	                                                                          
	                                                                       
	reporter.InvalidateLivenessAt(source, addresses)
	assertFreshReporterBatch(t, reporter, 20, nil, nil, nil)
	reporter.ReportLivenessAt(source, addresses[1:], nil, addresses[1:])
	assertFreshReporterBatch(t, reporter, 21, []uint32{1}, nil, []uint32{1})
}

func TestReporterFreshnessDeduplicatesInputAndDrainsAtScale(t *testing.T) {
	for _, n := range []int{20, 22, 255, 256, 257, 10000} {
		t.Run(fmt.Sprintf("N=%d", n), func(t *testing.T) {
			reporter, resolver, addresses := newReporterOnlineFixture(n)
			duplicates := append(append([]string(nil), addresses...), addresses...)
			evens := make([]string, 0, n)
			for i, address := range addresses {
				if i%2 == 0 {
					evens = append(evens, address, address)
				}
			}
			started := time.Now()
			reporter.ReportLivenessAt(reportSource(20, 1), duplicates, duplicates, evens)
			reportTime := time.Since(started)
			if got := resolver.calls.Load(); got != int64(n) {
				t.Fatalf("input lists repeated identity lookup: got=%d unique=%d", got, n)
			}
			seen := make(map[uint32]bool, n)
			batches := 0
			started = time.Now()
			for {
				sampled, offline, online := reporter.GetLivenessReportsAt(20)
				assertReporterOnlineBatch(t, sampled, offline, online)
				if len(sampled) == 0 {
					break
				}
				batches++
				for _, index := range sampled {
					if seen[index] {
						t.Fatalf("re-published index %d at same source", index)
					}
					seen[index] = true
				}
				for _, index := range offline {
					if index%2 == 0 {
						t.Fatalf("online index %d reported offline", index)
					}
				}
				for _, index := range online {
					if index%2 != 0 {
						t.Fatalf("offline index %d reported online", index)
					}
				}
				if len(offline)+len(online) != len(sampled) {
					t.Fatal("atomic input evidence lost during drain")
				}
			}
			drainTime := time.Since(started)
			if len(seen) != n || batches != (n+protocol.MaxLivenessReportsPerBlock-1)/protocol.MaxLivenessReportsPerBlock {
				t.Fatalf("page limit lost work: unique=%d batches=%d N=%d", len(seen), batches, n)
			}
			if resolver.calls.Load() != int64(n) {
				t.Fatal("drain unexpectedly repeated identity lookup")
			}
			assertFreshReporterBatch(t, reporter, 22, nil, nil, nil)
			if len(reporter.pending) != 0 {
				t.Fatalf("expired watermark growth: %d remaining", len(reporter.pending))
			}
			t.Logf("N=%d duplicateInputAddresses=%d uniqueResolverReads=%d batches=%d emitted=%d report=%s drain=%s StateDB/KV IO=0", n, len(duplicates)*2+len(evens), resolver.calls.Load(), batches, len(seen), reportTime, drainTime)
		})
	}
}

func TestReporterFreshnessLargeExpiredSetPreservesFreshWork(t *testing.T) {
	const n = 10000
	reporter, resolver, addresses := newReporterOnlineFixture(n)
	reporter.ReportLivenessAt(reportSource(1, 1), addresses, nil, addresses)
	reporter.ReportLivenessAt(reportSource(50, 1), addresses[:257], addresses[:257], nil)
	reads := resolver.calls.Load()
	sampled, offline, online := reporter.GetLivenessReportsAt(50)
	assertReporterOnlineBatch(t, sampled, offline, online)
	if len(sampled) != 256 || len(offline) != 256 || len(online) != 0 || len(reporter.pending) != 257 {
		t.Fatalf("stale entries displaced fresh work: samples=%d offline=%d online=%d retained=%d", len(sampled), len(offline), len(online), len(reporter.pending))
	}
	assertFreshReporterBatch(t, reporter, 50, []uint32{256}, []uint32{256}, nil)
	assertFreshReporterBatch(t, reporter, 52, nil, nil, nil)
	if len(reporter.pending) != 0 || resolver.calls.Load() != reads {
		t.Fatal("expiry retained entries or performed extra identity reads")
	}
}

func TestReporterFreshnessConcurrentInputAndDrain(t *testing.T) {
	const n = 10000
	reporter, _, addresses := newReporterOnlineFixture(n)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, address := range addresses {
			reporter.ReportLivenessAt(reportSource(5, 1), []string{address}, []string{address}, []string{address})
		}
	}()
	seen := make(map[uint32]bool, n)
	deadline := time.After(10 * time.Second)
	for {
		sampled, offline, online := reporter.GetLivenessReportsAt(5)
		assertReporterOnlineBatch(t, sampled, offline, online)
		if len(offline) != 0 || !slices.Equal(sampled, online) {
			t.Fatal("report update split across concurrent drains")
		}
		for _, index := range sampled {
			if seen[index] {
				t.Fatalf("concurrent drain re-published index %d", index)
			}
			seen[index] = true
		}
		select {
		case <-done:
			if len(seen) == n {
				assertFreshReporterBatch(t, reporter, 5, nil, nil, nil)
				assertFreshReporterBatch(t, reporter, 7, nil, nil, nil)
				return
			}
		case <-deadline:
			t.Fatalf("concurrent drain did not finish: emitted=%d/%d", len(seen), n)
		default:
		}
		runtime.Gosched()
	}
}
