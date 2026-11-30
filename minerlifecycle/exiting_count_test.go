package minerlifecycle

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"dex/interfaces"
	"dex/keys"
	"dex/liveness"
	"dex/pb"
)

func setNetworkFixture(s *testStore) {
	s.values[keys.KeyLivenessGlobal()], _ = json.Marshal(liveness.GlobalInfo{ActiveCount: 18, ProbationCnt: 1, LastProcessedHeight: s.height})
}

func requireExitingCount(t *testing.T, got Status, want int) {
	t.Helper()
	if !got.Consistent || got.Error != "" || got.Network == nil || got.Network.ExitingCount == nil || *got.Network.ExitingCount != want {
		t.Fatalf("want finalized exiting_count=%d, got %+v network=%+v", want, got, got.Network)
	}
}

func TestServiceExitingCountTracksPendingRecords(t *testing.T) {
	s := fixture(t, true)
	setNetworkFixture(s)
	var service Service
	got := service.Read(s, testAddress, "", Options{})
	requireExitingCount(t, got, 0)
	raw, err := json.Marshal(got.Network)
	if err != nil || !strings.Contains(string(raw), `"exiting_count":0`) {
		t.Fatalf("observed zero must be explicit: %s, %v", raw, err)
	}
	                                                                        
	                                                                        
	                                                                     
	addresses := []string{otherAddress, fmt.Sprintf("0x%040x", 3)}
	for i, address := range addresses {
		exitHeight := uint64(199)
		if i == 1 {
			exitHeight = 1
		}
		s.values[keys.KeyMinerExitRecord(address)] = packed(t, &pb.MinerExitRecord{MinerAddress: address, ExitHeight: exitHeight, RewardAddress: address})
		s.values[keys.KeyLivenessMiner(uint32(20+i))], _ = json.Marshal(liveness.MinerInfo{Address: address, Index: uint32(20 + i), State: liveness.StateFrozen, ExitHeight: exitHeight, Kicked: i == 1})
	}
	s.root++
	beforeKeys := s.keysRead
	got = service.Read(s, testAddress, "", Options{})
	requireExitingCount(t, got, 2)
	if s.keysRead-beforeKeys != 5 {
		t.Fatalf("exit projection added point reads: %d", s.keysRead-beforeKeys)
	}
	firstScans := s.scans
	for i := 0; i < 22; i++ {
		requireExitingCount(t, service.Read(s, fmt.Sprintf("0x%040x", 100+i), "", Options{}), 2)
	}
	if s.scans != firstScans {
		t.Fatalf("same-stamp callers rescanned exits: %d -> %d", firstScans, s.scans)
	}
	delete(s.values, keys.KeyMinerExitRecord(addresses[0]))
	s.root++
	requireExitingCount(t, service.Read(s, testAddress, "", Options{}), 1)
	delete(s.values, keys.KeyMinerExitRecord(addresses[1]))
	s.height++
	setNetworkFixture(s)
	requireExitingCount(t, service.Read(s, testAddress, "", Options{}), 0)
}

func TestServiceExitingCountRejectsMalformedRecordsWithoutCaching(t *testing.T) {
	cases := map[string]*pb.MinerExitRecord{
		"wrong owner":    {MinerAddress: testAddress, ExitHeight: 1},
		"bad address":    {MinerAddress: "invalid", ExitHeight: 1},
		"missing height": {MinerAddress: otherAddress},
		"future height":  {MinerAddress: otherAddress, ExitHeight: 201},
		"bad protobuf":   nil,
	}
	for name, record := range cases {
		t.Run(name, func(t *testing.T) {
			s := fixture(t, true)
			setNetworkFixture(s)
			key := keys.KeyMinerExitRecord(otherAddress)
			if record == nil {
				s.values[key] = []byte{0xff}
			} else {
				s.values[key] = packed(t, record)
			}
			var service Service
			got := service.Read(s, testAddress, "", Options{})
			if got.Consistent || got.Error == "" || (got.Network != nil && got.Network.ExitingCount != nil) {
				t.Fatalf("malformed exits became a known count: %+v", got)
			}
			                                                             
			s.values[key] = packed(t, &pb.MinerExitRecord{MinerAddress: otherAddress, ExitHeight: 1})
			requireExitingCount(t, service.Read(s, testAddress, "", Options{}), 1)
		})
	}
}

type changingExitStore struct{ *testStore }

func (s changingExitStore) ScanKVWithLimitOrderedAfter(prefix, after string, limit int, reverse bool) ([]interfaces.KVPair, error) {
	rows, err := s.testStore.ScanKVWithLimitOrderedAfter(prefix, after, limit, reverse)
	if prefix == keys.KeyMinerExitPrefix() {
		s.root++
	}
	return rows, err
}

func TestServiceExitingCountUnknownDuringSnapshotChange(t *testing.T) {
	s := fixture(t, true)
	setNetworkFixture(s)
	var service Service
	got := service.Read(changingExitStore{s}, testAddress, "", Options{})
	if got.Consistent || got.Error == "" || (got.Network != nil && got.Network.ExitingCount != nil) {
		t.Fatalf("changing state advertised an empty exit set: %+v", got)
	}
	requireExitingCount(t, service.Read(s, testAddress, "", Options{}), 0)
	                                                                   
	                                                                          
	got = service.Read(s, testAddress, "", Options{Accepted: func() (string, uint64) { return "other", s.height }})
	if got.Consistent || (got.Network != nil && got.Network.ExitingCount != nil) {
		t.Fatalf("runtime mismatch advertised a count: %+v", got)
	}
}
