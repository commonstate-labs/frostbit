package handlers

import (
	"context"
	"dex/pb"
	"dex/txpool"
	"errors"
	"fmt"
	"google.golang.org/protobuf/proto"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"
)

                                                                           
                                                                         
func (hm *HandlerManager) LocalMinerRPCHandler(chainID uint64) http.Handler {
	return hm.localMinerRPCHandler(chainID, func(tx *pb.AnyTx) {
		if hm.senderManager != nil {
			hm.senderManager.BroadcastTx(tx)
		}
	})
}

func (hm *HandlerManager) localMinerRPCHandler(chainID uint64, broadcast func(*pb.AnyTx)) http.Handler {
	                                                                           
	                                                                             
	replayBudget := rate.NewLimiter(1, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/miner/status", func(w http.ResponseWriter, r *http.Request) {
		if address := r.URL.Query().Get("address"); address != "" && address != hm.address {
			http.Error(w, "local miner address required", http.StatusForbidden)
			return
		}
		hm.HandleMinerLifecycle(w, r)
	})
	mux.HandleFunc("/gov/params", hm.HandleGovParams)
	mux.HandleFunc("/gov/proposals", hm.HandleGovProposals)
	mux.HandleFunc("/gov/proposal", hm.HandleGovProposal)
	mux.HandleFunc("/miner/tx", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.RawQuery != "" {
			http.Error(w, "query parameters unsupported", http.StatusBadRequest)
			return
		}
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/x-protobuf" {
			http.Error(w, "protobuf content required", http.StatusUnsupportedMediaType)
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		if err != nil {
			var sizeErr *http.MaxBytesError
			code := http.StatusBadRequest
			if errors.As(err, &sizeErr) {
				code = http.StatusRequestEntityTooLarge
			}
			http.Error(w, "invalid request body", code)
			return
		}
		var tx pb.AnyTx
		if err := pb.UnmarshalSanitize(raw, &tx); err != nil {
			http.Error(w, "invalid transaction", http.StatusBadRequest)
			return
		}
		if err := validateLocalMinerTx(&tx, hm.address, chainID); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		if hm.txPool == nil {
			http.Error(w, "transaction pool unavailable", http.StatusServiceUnavailable)
			return
		}
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		var added atomic.Bool
		err = hm.txPool.SubmitTxAndWait(ctx, &tx, host, func(string) {
			added.Store(true)
			                                                                       
			broadcast(&tx)
		})
		if err != nil {
			code := http.StatusInternalServerError
			if errors.Is(err, txpool.ErrSyncCatchUpBackpressure) || strings.Contains(err.Error(), "txpool queue is full") || strings.Contains(err.Error(), "txpool pending is full") {
				code = http.StatusTooManyRequests
			}
			http.Error(w, fmt.Sprintf("transaction admission failed: %v", err), code)
			return
		}
		if !added.Load() {
			                                                                   
			                                                                      
			                                                                      
			                                                                      
			if pending := hm.txPool.GetTransactionById(tx.GetTxId()); pending != nil {
				snapshot := proto.Clone(pending).(*pb.AnyTx)
				if validateLocalMinerTx(snapshot, hm.address, chainID) != nil || !proto.Equal(snapshot, &tx) {
					http.Error(w, "retry differs from the admitted miner transaction", http.StatusForbidden)
					return
				}
				if !replayBudget.Allow() {
					w.Header().Set("Retry-After", "1")
					http.Error(w, "miner transaction retry rate limited; retain the same transaction", http.StatusTooManyRequests)
					return
				}
				broadcast(snapshot)
			}
		}
		result, _ := proto.Marshal(&pb.StatusResponse{Status: "ok", Info: "Transaction admitted"})
		w.Header().Set("Content-Type", "application/x-protobuf")
		_, _ = w.Write(result)
	})
	return mux
}

func validateLocalMinerTx(tx *pb.AnyTx, address string, chainID uint64) error {
	var base *pb.BaseMessage
	if m := tx.GetMinerTx(); m != nil {
		if m.Op != pb.OrderOp_ADD && m.Op != pb.OrderOp_REMOVE {
			return fmt.Errorf("unsupported miner operation")
		}
		base = m.Base
	} else if m := tx.GetMinerInfoTx(); m != nil {
		base = m.Base
	} else if p := tx.GetGovProposalTx(); p != nil {
		base = p.Base
	} else if v := tx.GetGovVoteTx(); v != nil {
		base = v.Base
	} else {
		return fmt.Errorf("only miner and governance transactions are accepted")
	}
	if base == nil || base.FromAddress != address || chainID == 0 || base.ChainId != chainID {
		return fmt.Errorf("transaction does not match local miner identity and chain")
	}
	return nil
}
