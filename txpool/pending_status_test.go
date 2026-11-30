package txpool

import (
	"dex/assetid"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"strconv"
	"testing"
	"time"

	"dex/config"
	"dex/keys"
	"dex/pb"

	"github.com/cockroachdb/pebble"
	lru "github.com/hashicorp/golang-lru"
	"google.golang.org/protobuf/proto"
)

const pendingStatusOwner = "0x1111111111111111111111111111111111111111"

func pendingStatusPool(t *testing.T) *TxPool {
	t.Helper()
	cache, err := lru.New(25000)
	if err != nil {
		t.Fatal(err)
	}
	short, _ := lru.New(25000)
	return &TxPool{cfg: config.DefaultConfig(), pendingAnyTxCache: cache, shortPendingAnyTxCache: short,
		pendingAdmissions: make(map[string]*pendingAdmission), pendingAccounts: make(map[string]*pendingAccount)}
}

func addPendingStatusTx(p *TxPool, owner string, nonce uint64, now time.Time) string {
	id := fmt.Sprintf("%s-%d", owner, nonce)
	tx := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{Base: &pb.BaseMessage{TxId: id, FromAddress: owner, Nonce: nonce, Status: pb.Status_PENDING}, To: owner, Amount: "1", TokenAddress: assetid.FB}}}
	entry := &pendingAdmission{owner: owner, nonce: nonce, fee: big.NewInt(1000), bytes: 100, expires: now.Add(time.Hour), accountNonce: true}
	p.mu.Lock()
	p.pendingAnyTxCache.Add(id, tx)
	p.trackAdmissionLocked(id, entry)
	p.mu.Unlock()
	return id
}

func TestPendingStatusNoncePrefix(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		nonces                  []uint64
		finalized, queried, gap uint64
		state                   string
		lookups                 int
	}{
		{"missing zero", []uint64{3}, 0, 3, 0, "waiting_previous", 1},
		{"missing middle", []uint64{0, 1, 3}, 0, 3, 2, "waiting_previous", 3},
		{"contiguous", []uint64{0, 1, 2, 3}, 0, 3, 4, "pending", 5},
		{"large exact integers", []uint64{1<<53 + 3}, 1<<53 + 1, 1<<53 + 3, 1<<53 + 1, "waiting_previous", 1},
		{"uint64 end", []uint64{^uint64(0) - 1}, ^uint64(0) - 1, ^uint64(0) - 1, ^uint64(0), "pending", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, now := pendingStatusPool(t), time.Now()
			for _, nonce := range tc.nonces {
				addPendingStatusTx(p, pendingStatusOwner, nonce, now)
			}
			before := p.pendingAnyTxCache.Keys()
			raw, _ := proto.Marshal(&pb.Account{Nonce: tc.finalized})
			reads := 0
			status, lookups := p.inspectPendingTransaction(fmt.Sprintf("%s-%d", pendingStatusOwner, tc.queried), func() time.Time { return now }, func(key string) ([]byte, error) {
				reads++
				if key != keys.KeyAccount(pendingStatusOwner) {
					t.Fatalf("unexpected I/O key %s", key)
				}
				if !p.mu.TryLock() {
					t.Fatal("database I/O held pool lock")
				}
				p.mu.Unlock()
				return raw, nil
			})
			if status.State != tc.state || status.TxNonce != strconv.FormatUint(tc.queried, 10) || status.FinalizedNonce != strconv.FormatUint(tc.finalized, 10) || status.PendingFirstGapNonce != strconv.FormatUint(tc.gap, 10) {
				t.Fatalf("unexpected %+v", status)
			}
			if reads != 1 || lookups != tc.lookups {
				t.Fatalf("reads=%d lookups=%d", reads, lookups)
			}
			if !reflect.DeepEqual(before, p.pendingAnyTxCache.Keys()) {
				t.Fatal("diagnosis changed LRU order")
			}
		})
	}
}

func TestPendingStatusUnknownBoundaries(t *testing.T) {
	for _, mode := range []string{"absent", "expired", "protocol", "non-account", "db-error", "bad-account", "removed-during-read", "expired-during-read", "different-content", "finalized", "max-uint64", "inconsistent-index", "expired-prefix"} {
		t.Run(mode, func(t *testing.T) {
			p, now := pendingStatusPool(t), time.Now()
			id := addPendingStatusTx(p, pendingStatusOwner, 3, now)
			raw, _ := proto.Marshal(&pb.Account{})
			switch mode {
			case "absent":
				id = "absent"
			case "expired":
				p.pendingAdmissions[id].expires = now
			case "protocol":
				p.pendingAdmissions[id].accountNonce = false
				p.pendingAnyTxCache.Add(id, &pb.AnyTx{Content: &pb.AnyTx_CertSignTx{CertSignTx: &pb.CertSignTx{Base: &pb.BaseMessage{TxId: id, FromAddress: pendingStatusOwner, Nonce: 3}}}})
			case "non-account":
				p.pendingAdmissions[id].owner = "__protocol__"
			case "finalized":
				raw, _ = proto.Marshal(&pb.Account{Nonce: 4})
			case "max-uint64":
				id = addPendingStatusTx(p, pendingStatusOwner, ^uint64(0), now)
				raw, _ = proto.Marshal(&pb.Account{Nonce: ^uint64(0)})
			case "inconsistent-index":
				delete(p.pendingAccounts[pendingStatusOwner].nonces, 3)
			case "expired-prefix":
				prefix := addPendingStatusTx(p, pendingStatusOwner, 0, now)
				p.pendingAdmissions[prefix].expires = now
			}
			reads, clockCalls := 0, 0
			status, _ := p.inspectPendingTransaction(id, func() time.Time {
				clockCalls++
				if mode == "expired-during-read" && clockCalls > 1 {
					return now.Add(2 * time.Hour)
				}
				return now
			}, func(string) ([]byte, error) {
				reads++
				switch mode {
				case "db-error":
					return nil, errors.New("unavailable")
				case "bad-account":
					return []byte{0xff}, nil
				case "removed-during-read":
					p.mu.Lock()
					p.removePendingLocked(id)
					p.mu.Unlock()
				case "different-content":
					value, _ := p.pendingAnyTxCache.Peek(id)
					value.(*pb.AnyTx).Content = &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{Base: &pb.BaseMessage{TxId: id, FromAddress: pendingStatusOwner, Nonce: 3}}}
				}
				return raw, nil
			})
			if status.State != "unknown" || status.TxNonce != "" || status.PendingFirstGapNonce != "" || status.FinalizedNonce != "" {
				t.Fatalf("false certainty: %+v", status)
			}
			wantReads := 1
			if mode == "absent" || mode == "expired" || mode == "protocol" || mode == "non-account" {
				wantReads = 0
			}
			if reads != wantReads {
				t.Fatalf("reads=%d want=%d", reads, wantReads)
			}
		})
	}
}

func TestPendingStatusKnownMissingAccount(t *testing.T) {
	p, now := pendingStatusPool(t), time.Now()
	id := addPendingStatusTx(p, pendingStatusOwner, 3, now)
	s, _ := p.inspectPendingTransaction(id, func() time.Time { return now }, func(string) ([]byte, error) { return nil, pebble.ErrNotFound })
	if s.State != "waiting_previous" || s.FinalizedNonce != "0" || s.PendingFirstGapNonce != "0" {
		t.Fatalf("%+v", s)
	}
}

func TestPendingStatusWorkBoundIndependentOfOtherAccounts(t *testing.T) {
	for _, count := range []int{2047, 2048, 2049} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			p, now := pendingStatusPool(t), time.Now()
			var id string
			for i := 0; i < count; i++ {
				id = addPendingStatusTx(p, pendingStatusOwner, uint64(i), now)
			}
			                                                                   
			                                                                 
			for i := 0; i < 10000; i++ {
				addPendingStatusTx(p, fmt.Sprintf("0x%040x", i+42), 0, now)
			}
			reads := 0
			s, lookups := p.inspectPendingTransaction(id, func() time.Time { return now }, func(key string) ([]byte, error) {
				reads++
				if key != keys.KeyAccount(pendingStatusOwner) {
					t.Fatal(key)
				}
				return nil, pebble.ErrNotFound
			})
			if reads != 1 {
				t.Fatalf("reads=%d", reads)
			}
			if count <= 2048 {
				if s.State != "pending" || lookups != count+1 {
					t.Fatalf("state=%s probes=%d", s.State, lookups)
				}
			} else if s.State != "unknown" || lookups != 0 {
				t.Fatalf("overflow accepted %+v probes=%d", s, lookups)
			}
		})
	}
}

func TestPendingStatusUsesProductionAccountStore(t *testing.T) {
	p := newAdmissionPool(t, nil, "")
	setAdmissionAccount(t, p, pendingStatusOwner, 1, "100000000000")
	id := addPendingStatusTx(p, pendingStatusOwner, 3, time.Now())
	s := p.InspectPendingTransaction(id)
	if s.State != "waiting_previous" || s.FinalizedNonce != "1" || s.PendingFirstGapNonce != "1" {
		t.Fatalf("%+v", s)
	}
}
