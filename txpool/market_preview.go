package txpool

import (
	"crypto/rand"
	"dex/pb"
	"encoding/hex"
)

                                                                          
                                                                              
func (p *TxPool) MarketRevision() uint64 { return p.marketRevision.Load() }

                                                                           
                                                                         
func (p *TxPool) ClaimMarketPreview(tx *pb.AnyTx) string {
	if tx == nil || (tx.GetOrderTx() == nil && tx.GetFutureOrderTx() == nil && tx.GetFutureOrderCancelTx() == nil) {
		return ""
	}
	var raw [16]byte
	rand.Read(raw[:])
	ticket := hex.EncodeToString(raw[:])
	id := tx.GetTxId()
	p.mu.Lock()
	defer p.mu.Unlock()
	item, _ := p.pendingAnyTxCache.Peek(id)
	entry := p.pendingAdmissions[id]
	if item != tx || entry == nil || !entry.market || entry.previewTicket != "" {
		return ""
	}
	entry.previewTicket = ticket
	p.marketRevision.Add(1)
	return ticket
}

                                                                           
                                                                            
                                                                                
func (p *TxPool) MarketCandidates() ([]*pb.AnyTx, map[string]string, uint64, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	seq := p.marketRevision.Load()
	if p.marketOrders == 0 {
		return nil, nil, seq, true
	}
	if len(p.pendingAdmissions) > 8192 || p.pendingBytes > 8<<20 {
		return nil, nil, seq, false
	}
	txs := make([]*pb.AnyTx, 0, len(p.pendingAdmissions))
	tickets := make(map[string]string)
	for id, entry := range p.pendingAdmissions {
		item, _ := p.pendingAnyTxCache.Peek(id)
		tx, _ := item.(*pb.AnyTx)
		if tx == nil {
			return nil, nil, seq, false
		}
		if entry.previewTicket != "" {
			tickets[id] = entry.previewTicket
		}
		txs = append(txs, tx)
	}
	return txs, tickets, seq, true
}
