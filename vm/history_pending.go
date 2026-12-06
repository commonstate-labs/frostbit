package vm

import (
	dbpkg "dex/db"
	"dex/liveness"
	"dex/pb"
	"fmt"
	"strings"

	"google.golang.org/protobuf/proto"
)

type historyPendingWriter interface {
	PrepareHistoryPending(uint64, *pb.GetBlockResponse) error
	RecoverHistoryPending(uint64) error
	RecoverHistoryPendingBundle(uint64) (*pb.GetBlockResponse, error)
}

func (x *Executor) historyChainID() uint64 {
	if x.networkChainID != 0 {
		return x.networkChainID
	}
	return pb.GetDefaultChainID()
}

func (x *Executor) recoverHistoryPending() error {
	if !x.explorerObserver || !x.explorerObserverBound {
		return nil
	}
	if writer, ok := x.DB.(historyPendingWriter); ok {
		bundle, err := writer.RecoverHistoryPendingBundle(x.historyChainID())
		if err != nil {
			return err
		}
		if bundle != nil {
			x.historyRecoveryNeeded = true
		}
		if x.historyRecoveryNeeded {
			return x.refreshHistoryRuntimeLocked()
		}
	}
	return nil
}

                                                                              
                                                                              
                                          
func (x *Executor) RefreshHistoryRuntime() error {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.historyRecoveryNeeded = true
	return x.refreshHistoryRuntimeLocked()
}

func (x *Executor) refreshHistoryRuntimeLocked() error {
	x.ResetHotStateCache()
	if tracker, ok := x.LivenessTracker.(*liveness.Tracker); ok && tracker != nil {
		if err := tracker.ReloadFromDBChecked(); err != nil {
			return fmt.Errorf("reload liveness after interrupted commit: %w", err)
		}
		if reconciler, ok := x.DB.(interface {
			ReconcileMinerIndexFromLiveness(dbpkg.MinerIndexSource) (int, error)
		}); ok {
			if _, err := reconciler.ReconcileMinerIndexFromLiveness(tracker); err != nil {
				return err
			}
		}
	}
	if x.CertChainTracker != nil {
		checked, ok := x.CertChainTracker.(interface{ ReloadFromDBChecked() error })
		if !ok {
			return fmt.Errorf("cert tracker does not support checked history recovery")
		}
		if err := checked.ReloadFromDBChecked(); err != nil {
			return fmt.Errorf("reload certificates after interrupted commit: %w", err)
		}
	}
	if invalidator, ok := x.DB.(interface{ InvalidateMinerCache() }); ok {
		invalidator.InvalidateMinerCache()
	}
	if err := x.loadWitnessState(true); err != nil {
		return err
	}
	if reader, ok := x.DB.(finalizedStateHeightReader); ok {
		height, _, err := reader.GetFinalizedStateHeight()
		if err != nil {
			return err
		}
		if x.WitnessService != nil {
			x.WitnessService.SetCurrentHeight(height)
		}
	}
	x.historyRecoveryNeeded = false
	return nil
}

                                                                             
                                                                    
func MaterializeFinalizedPBBlock(b *pb.Block, receipts []*Receipt) *pb.Block {
	if b == nil {
		return nil
	}
	finalized, ok := proto.Clone(b).(*pb.Block)
	if !ok || finalized == nil || finalized.Header == nil || len(finalized.Body) == 0 {
		return finalized
	}
	byID := make(map[string]*Receipt, len(receipts))
	for _, receipt := range receipts {
		if receipt != nil && receipt.BlockHeight == finalized.Header.Height {
			byID[receipt.TxID] = receipt
		}
	}
	for _, tx := range finalized.Body {
		if tx == nil || tx.GetBase() == nil {
			continue
		}
		receipt := byID[tx.GetTxId()]
		if receipt == nil {
			continue
		}
		base := tx.GetBase()
		switch strings.ToUpper(strings.TrimSpace(receipt.Status)) {
		case "SUCCEED", "SUCCESS":
			base.Status = pb.Status_SUCCEED
		case "FAILED", "FAIL":
			base.Status = pb.Status_FAILED
		default:
			continue
		}
		base.ExecutedHeight = finalized.Header.Height
	}
	return finalized
}

                                                                            
                                                                              
                                                                                
func (x *Executor) prepareHistoryPending(finalized *pb.Block, model *pb.BlockReadModel) error {
	if !x.explorerObserver || !x.explorerObserverBound {
		return nil
	}
	writer, ok := x.DB.(historyPendingWriter)
	if !ok {
		return nil
	}                                                               
	if finalized == nil || finalized.Header == nil || model == nil {
		return fmt.Errorf("incomplete observer history journal")
	}
	return writer.PrepareHistoryPending(x.historyChainID(), &pb.GetBlockResponse{Block: finalized, ReadModel: model})
}
