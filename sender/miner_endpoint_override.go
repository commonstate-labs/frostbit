package sender

import (
	"crypto/sha256"
	"dex/pb"
	"encoding/binary"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	MinerEndpointProtocolVersion        uint32 = 1
	MinerEndpointChallengeNonceSize            = 32
	maxMinerEndpointOverrides                  = 1024
	minerEndpointOverrideTTL                   = 30 * time.Minute
	minerEndpointMaxConsecutiveFailures        = 3

	minerEndpointClaimDomain         = "DEX_MINER_ENDPOINT_CLAIM_V1"
	minerEndpointChallengeDomain     = "DEX_MINER_ENDPOINT_CHALLENGE_V1"
	minerEndpointChallengeRespDomain = "DEX_MINER_ENDPOINT_CHALLENGE_RESP_V1"
)

                                                                         
                                                                      
type MinerEndpointOverrideEntry struct {
	Address             string
	ChainEndpoint       string
	NewEndpoint         string
	NewIP               string
	Sequence            uint64
	ExpiresAt           time.Time
	ConsecutiveFailures int
}

                                                                           
                                                                                   
                                                                 
type MinerEndpointOverrideStore struct {
	count        atomic.Int32
	mu           sync.Mutex
	entries      map[string]*MinerEndpointOverrideEntry
	byEndpoint   map[string]string                          
	lastSequence map[string]uint64                                                       
	ttl          time.Duration
	nowFn        func() time.Time
}

func NewMinerEndpointOverrideStore() *MinerEndpointOverrideStore {
	return &MinerEndpointOverrideStore{
		entries:      make(map[string]*MinerEndpointOverrideEntry),
		byEndpoint:   make(map[string]string),
		lastSequence: make(map[string]uint64),
		ttl:          minerEndpointOverrideTTL,
		nowFn:        time.Now,
	}
}

func (s *MinerEndpointOverrideStore) now() time.Time {
	if s != nil && s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func (s *MinerEndpointOverrideStore) Len() int {
	if s == nil {
		return 0
	}
	return int(s.count.Load())
}

                                                                        
func (s *MinerEndpointOverrideStore) LastSequence(address string) uint64 {
	if s == nil || address == "" {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastSequence[address]
}

                                                                          
                                                                             
                                                                      
func (s *MinerEndpointOverrideStore) Resolve(address, currentChainEndpoint string) (string, bool) {
	if s == nil || address == "" || s.count.Load() == 0 {
		return "", false
	}
	now := s.now()
	currentChainEndpoint = strings.TrimSpace(currentChainEndpoint)

	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[address]
	if !ok || entry == nil {
		return "", false
	}
	if !now.Before(entry.ExpiresAt) || entry.ChainEndpoint != currentChainEndpoint {
		s.deleteLocked(address)
		return "", false
	}
	return entry.NewEndpoint, true
}

                                                                              
func (s *MinerEndpointOverrideStore) MatchesIP(address, currentChainEndpoint, sourceIP string) bool {
	if s == nil || address == "" || sourceIP == "" || s.count.Load() == 0 {
		return false
	}
	ep, ok := s.Resolve(address, currentChainEndpoint)
	if !ok {
		return false
	}
	host := ep
	if h, _, err := net.SplitHostPort(ep); err == nil {
		host = h
	}
	expected := net.ParseIP(strings.Trim(host, "[]"))
	actual := net.ParseIP(strings.Trim(sourceIP, "[]"))
	return expected != nil && actual != nil && expected.Equal(actual)
}

                                                                              
func (s *MinerEndpointOverrideStore) Apply(address, chainEndpoint, newEndpoint string, sequence uint64, now time.Time) bool {
	if s == nil || address == "" || newEndpoint == "" || sequence == 0 {
		return false
	}
	host, _, err := net.SplitHostPort(newEndpoint)
	if err != nil || net.ParseIP(host) == nil {
		return false
	}
	if now.IsZero() {
		now = s.now()
	}
	chainEndpoint = strings.TrimSpace(chainEndpoint)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = make(map[string]*MinerEndpointOverrideEntry)
		s.byEndpoint = make(map[string]string)
		s.lastSequence = make(map[string]uint64)
	}
	if sequence <= s.lastSequence[address] {
		return false
	}
	if old, exists := s.entries[address]; exists && old != nil {
		delete(s.byEndpoint, old.NewEndpoint)
	}
	if _, exists := s.entries[address]; !exists && len(s.entries) >= maxMinerEndpointOverrides {
		s.evictOneLocked(now)
	}
	ttl := s.ttl
	if ttl <= 0 {
		ttl = minerEndpointOverrideTTL
	}
	s.entries[address] = &MinerEndpointOverrideEntry{
		Address:       address,
		ChainEndpoint: chainEndpoint,
		NewEndpoint:   newEndpoint,
		NewIP:         host,
		Sequence:      sequence,
		ExpiresAt:     now.Add(ttl),
	}
	s.byEndpoint[newEndpoint] = address
	if len(s.lastSequence) >= maxMinerEndpointOverrides*2 {
		for k := range s.lastSequence {
			if _, active := s.entries[k]; !active {
				delete(s.lastSequence, k)
				if len(s.lastSequence) < maxMinerEndpointOverrides*2 {
					break
				}
			}
		}
	}
	s.lastSequence[address] = sequence
	s.count.Store(int32(len(s.entries)))
	return true
}

                                                                             
                                                                             
func (s *MinerEndpointOverrideStore) RecordSendResult(endpoint string, err error) {
	if s == nil || endpoint == "" || s.count.Load() == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	addr, ok := s.byEndpoint[endpoint]
	if !ok {
		return
	}
	entry := s.entries[addr]
	if entry == nil {
		delete(s.byEndpoint, endpoint)
		return
	}
	if err == nil {
		entry.ConsecutiveFailures = 0
		return
	}
	if !IsRemoteUnreachableSendError(err) {
		return
	}
	entry.ConsecutiveFailures++
	if entry.ConsecutiveFailures >= minerEndpointMaxConsecutiveFailures {
		s.deleteLocked(addr)
	}
}

func (s *MinerEndpointOverrideStore) deleteLocked(address string) {
	if old, exists := s.entries[address]; exists {
		if old != nil && s.byEndpoint[old.NewEndpoint] == address {
			delete(s.byEndpoint, old.NewEndpoint)
		}
		delete(s.entries, address)
		s.count.Store(int32(len(s.entries)))
	}
}

func (s *MinerEndpointOverrideStore) evictOneLocked(now time.Time) {
	var oldestAddr string
	var oldestExp time.Time
	for addr, e := range s.entries {
		if e == nil || !now.Before(e.ExpiresAt) {
			s.deleteLocked(addr)
			return
		}
		if oldestAddr == "" || e.ExpiresAt.Before(oldestExp) {
			oldestAddr, oldestExp = addr, e.ExpiresAt
		}
	}
	if oldestAddr != "" {
		s.deleteLocked(oldestAddr)
	}
}

func writeLenPrefixedString(h interface{ Write([]byte) (int, error) }, s string) {
	var u4 [4]byte
	binary.BigEndian.PutUint32(u4[:], uint32(len(s)))
	_, _ = h.Write(u4[:])
	_, _ = h.Write([]byte(s))
}

func ComputeMinerEndpointClaimDigest(claim *pb.MinerEndpointClaim) []byte {
	h := sha256.New()
	h.Write([]byte(minerEndpointClaimDomain))
	var u4 [4]byte
	var u8 [8]byte
	if claim != nil {
		binary.BigEndian.PutUint32(u4[:], claim.Version)
		h.Write(u4[:])
		binary.BigEndian.PutUint64(u8[:], claim.ChainId)
		h.Write(u8[:])
		writeLenPrefixedString(h, claim.MinerAddress)
		writeLenPrefixedString(h, claim.ChainEndpoint)
		writeLenPrefixedString(h, claim.NewEndpoint)
		binary.BigEndian.PutUint64(u8[:], claim.Sequence)
		h.Write(u8[:])
	}
	return h.Sum(nil)
}

func ComputeMinerEndpointChallengeDigest(ch *pb.MinerEndpointChallenge) []byte {
	h := sha256.New()
	h.Write([]byte(minerEndpointChallengeDomain))
	var u4 [4]byte
	var u8 [8]byte
	if ch != nil {
		binary.BigEndian.PutUint32(u4[:], ch.Version)
		h.Write(u4[:])
		binary.BigEndian.PutUint64(u8[:], ch.ChainId)
		h.Write(u8[:])
		writeLenPrefixedString(h, ch.Challenger)
		writeLenPrefixedString(h, ch.MinerAddress)
		writeLenPrefixedString(h, ch.TargetEndpoint)
		binary.BigEndian.PutUint64(u8[:], ch.Sequence)
		h.Write(u8[:])
		h.Write(ch.Nonce)
	}
	return h.Sum(nil)
}

func ComputeMinerEndpointChallengeResponseDigest(ch *pb.MinerEndpointChallenge, resp *pb.MinerEndpointChallengeResponse) []byte {
	h := sha256.New()
	h.Write([]byte(minerEndpointChallengeRespDomain))
	var u4 [4]byte
	var u8 [8]byte
	if resp != nil {
		binary.BigEndian.PutUint32(u4[:], resp.Version)
		h.Write(u4[:])
		binary.BigEndian.PutUint64(u8[:], resp.ChainId)
		h.Write(u8[:])
		writeLenPrefixedString(h, resp.Challenger)
		writeLenPrefixedString(h, resp.MinerAddress)
		writeLenPrefixedString(h, resp.TargetEndpoint)
		binary.BigEndian.PutUint64(u8[:], resp.Sequence)
		h.Write(u8[:])
		h.Write(resp.Nonce)
	}
	if ch != nil {
		sigHash := sha256.Sum256(ch.Signature)
		h.Write(sigHash[:])
	}
	return h.Sum(nil)
}
