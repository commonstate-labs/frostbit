package txpool

import (
	"errors"
	"strconv"
	"time"

	"dex/keys"
	"dex/pb"
	"dex/protocol"
	statedb "dex/stateDB"

	"github.com/cockroachdb/pebble"
	"google.golang.org/protobuf/proto"
)

                                                                                
                                                                                 
                                                                             
type PendingTransactionStatus struct {
	State                string `json:"state"`
	TxID                 string `json:"tx_id"`
	TxNonce              string `json:"tx_nonce,omitempty"`
	FinalizedNonce       string `json:"finalized_nonce,omitempty"`
	PendingFirstGapNonce string `json:"pending_first_gap_nonce,omitempty"`
	ObservedHeight       string `json:"observed_height,omitempty"`
	Reason               string `json:"reason,omitempty"`
}

func unknownPendingTransaction(txID, reason string) PendingTransactionStatus {
	return PendingTransactionStatus{State: "unknown", TxID: txID, Reason: reason}
}

                                                                               
                                                                              
                                                                          
func (p *TxPool) InspectPendingTransaction(txID string) PendingTransactionStatus {
	if p == nil || p.dbManager == nil {
		return unknownPendingTransaction(txID, "unavailable")
	}
	status, _ := p.inspectPendingTransaction(txID, time.Now, p.dbManager.Get)
	return status
}

                                                                            
                                                                               
func (p *TxPool) inspectPendingTransaction(txID string, clock func() time.Time, get func(string) ([]byte, error)) (PendingTransactionStatus, int) {
	now := clock()
	p.mu.RLock()
	entry, tx, ok := p.pendingStatusEntryLocked(txID, now)
	if !ok {
		p.mu.RUnlock()
		return unknownPendingTransaction(txID, "not_pending"), 0
	}
	owner, nonce, content := entry.owner, entry.nonce, tx.Content
	p.mu.RUnlock()

	                                                 
	raw, err := get(keys.KeyAccount(owner))
	if err != nil && !errors.Is(err, pebble.ErrNotFound) && !errors.Is(err, statedb.ErrNotFound) {
		return unknownPendingTransaction(txID, "account_unavailable"), 0
	}
	var account pb.Account
	if err == nil && len(raw) > 0 {
		if proto.Unmarshal(raw, &account) != nil {
			return unknownPendingTransaction(txID, "account_unavailable"), 0
		}
	}

	p.mu.RLock()
	defer p.mu.RUnlock()
	now = clock()
	current, currentTx, ok := p.pendingStatusEntryLocked(txID, now)
	if !ok || current != entry || currentTx != tx || currentTx.Content != content || current.owner != owner || current.nonce != nonce {
		return unknownPendingTransaction(txID, "changed"), 0
	}
	if p.cfg == nil || p.cfg.TxPool.MaxPendingPerAccount <= 0 || nonce == ^uint64(0) || nonce < account.Nonce || nonce-account.Nonce > p.cfg.TxPool.MaxFutureNonceGap {
		return unknownPendingTransaction(txID, "outside_window"), 0
	}
	index := p.pendingAccounts[owner]
	if index == nil || index.txs[txID] != entry || index.nonces[nonce] != txID || len(index.nonces) > p.cfg.TxPool.MaxPendingPerAccount {
		return unknownPendingTransaction(txID, "index_unavailable"), 0
	}
	firstGap := account.Nonce
	lookups := 0
	for {
		lookups++
		id, exists := index.nonces[firstGap]
		if !exists {
			break
		}
		                                                                       
		prefixEntry, _, live := p.pendingStatusEntryLocked(id, now)
		if !live || prefixEntry.owner != owner || prefixEntry.nonce != firstGap || index.txs[id] != prefixEntry {
			return unknownPendingTransaction(txID, "index_unavailable"), lookups
		}
		                                                                      
		                                                                     
		if lookups > p.cfg.TxPool.MaxPendingPerAccount || firstGap-account.Nonce > p.cfg.TxPool.MaxFutureNonceGap || firstGap == ^uint64(0) {
			return unknownPendingTransaction(txID, "outside_window"), lookups
		}
		firstGap++
	}
	state := "pending"
	if firstGap < nonce {
		state = "waiting_previous"
	}
	return PendingTransactionStatus{
		State: state, TxID: txID, TxNonce: strconv.FormatUint(nonce, 10),
		FinalizedNonce: strconv.FormatUint(account.Nonce, 10), PendingFirstGapNonce: strconv.FormatUint(firstGap, 10),
	}, lookups
}

                                                                                
func (p *TxPool) pendingStatusEntryLocked(txID string, now time.Time) (*pendingAdmission, *pb.AnyTx, bool) {
	entry := p.pendingAdmissions[txID]
	if entry == nil || !entry.accountNonce || !now.Before(entry.expires) || !protocol.IsCanonicalAccountAddress(entry.owner) || p.pendingAnyTxCache == nil {
		return nil, nil, false
	}
	value, ok := p.pendingAnyTxCache.Peek(txID)
	tx, typed := value.(*pb.AnyTx)
	if !ok || !typed || tx == nil || !pb.TxRequiresAccountNonce(tx) {
		return nil, nil, false
	}
	base := tx.GetBase()
	if base == nil || base.TxId != txID || base.FromAddress != entry.owner || base.Nonce != entry.nonce || base.Status != pb.Status_PENDING || base.ExecutedHeight != 0 {
		return nil, nil, false
	}
	return entry, tx, true
}
