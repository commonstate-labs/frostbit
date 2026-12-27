package txpool

import (
	"dex/lifecycle"
	"dex/pb"
	"errors"
	"fmt"
	"log"
	"sync/atomic"
	"time"
)

var (
	lastOracleRejectLogUnix atomic.Int64
	oracleRejectDropped     atomic.Int64
)

                     
type txMsgType int

const (
	msgAddTx txMsgType = iota
	msgRemoveTx
)

                                                                                    
type OnTxAddedCallback func(txID string)

                                                                
type txPoolMessage struct {
	Bytes   int64
	Type    txMsgType
	AnyTx   *pb.AnyTx
	IP      string
	OnAdded OnTxAddedCallback
	Result  chan<- error
}

type txPoolQueue struct {
	pool      *TxPool
	validator TxValidator
	MsgChan   chan *txPoolMessage
}

                                       
type TxValidator interface {
	CheckAnyTx(tx *pb.AnyTx) error
}

                                          
func newTxPoolQueue(pool *TxPool, validator TxValidator) *txPoolQueue {
	size := 10000
	if pool != nil && pool.cfg != nil && pool.cfg.TxPool.MessageQueueSize > 0 {
		size = pool.cfg.TxPool.MessageQueueSize
	}
	return &txPoolQueue{
		pool:      pool,
		validator: validator,
		MsgChan:   make(chan *txPoolMessage, size),
	}
}

func (tq *txPoolQueue) runLoop() {
	defer tq.pool.wg.Done()
	                                                               

	for {
		select {
		case <-tq.pool.stopChan:
			return
		case msg := <-tq.MsgChan:
			if msg == nil {
				continue
			}
			tq.pool.queuedBytes.Add(-msg.Bytes)
			switch msg.Type {
			case msgAddTx:
				if tq.pool.emergency.IsStopped() {                                         
					reportAdmissionResult(msg.Result, lifecycle.ErrEmergencyStop)
					continue
				}
				reportAdmissionResult(msg.Result, tq.handleAddTx(msg.AnyTx, msg.IP, msg.OnAdded))
			case msgRemoveTx:
				txID := msg.AnyTx.GetTxId()
				tq.pool.RemoveTx(txID)
				tq.pool.Logger.Debug("[TxPoolQueue] removed tx=%s from TxPool", txID)
			default:
				tq.pool.Logger.Debug("[TxPoolQueue] unknown msg type: %d", msg.Type)
			}
		}
	}
}

func reportAdmissionResult(result chan<- error, err error) {
	if result == nil {
		return
	}
	result <- err
}

func (tq *txPoolQueue) handleAddTx(incoming *pb.AnyTx, ip string, onAdded OnTxAddedCallback) error {
	if incoming == nil {
		return fmt.Errorf("nil transaction")
	}
	txID := incoming.GetTxId()
	if txID == "" {
		log.Println("[TxPoolQueue] AddTx but no txID, skip.")
		return fmt.Errorf("empty tx id")
	}

	if tq.pool.HasTransaction(txID) {
		return nil
	}

	base := incoming.GetBase()
	if base == nil {
		tq.pool.Logger.Warn("[TxPoolQueue] tx=%s dropped: missing BaseMessage", txID)
		return fmt.Errorf("missing BaseMessage")
	}

	         
	isNew, err := tq.pool.storeAnyTx(incoming)
	if err != nil {
		if errors.Is(err, ErrPendingAdmission) && incoming.GetOracleReportTx() != nil {
			tq.pool.Logger.Debug("[TxPoolQueue] oracle tx=%s dropped: %v", txID, err)
			n := oracleRejectDropped.Add(1)
			nowUnix := time.Now().Unix()
			prev := lastOracleRejectLogUnix.Load()
			if nowUnix-prev >= 5 && lastOracleRejectLogUnix.CompareAndSwap(prev, nowUnix) {
				dropped := oracleRejectDropped.Swap(0)
				if dropped == 0 {
					dropped = n
				}
				tq.pool.Logger.Warn("[TxPoolQueue] dropped %d stale/invalid oracle report txs in last window (latest: %v)", dropped, err)
			}
			return err
		}
		tq.pool.Logger.Warn("[TxPoolQueue] tx=%s dropped: store fail: %v", txID, err)
		return err
	}

	                                                                                                                              
	if isNew && onAdded != nil {
		onAdded(txID)
	}
	return nil
}
