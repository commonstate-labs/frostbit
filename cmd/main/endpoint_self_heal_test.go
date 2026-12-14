package main

import (
	"context"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/types"
	"dex/utils"
	"dex/vm"
	"errors"
	"math/big"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

func TestEndpointSelfHealWatcherMajorityNATDomainAndAutoMinerInfoTx(t *testing.T) {
	const chainID uint64 = 51025
	km := utils.NewKeyManager()
	if err := km.InitKeyRandom(); err != nil {
		t.Fatal(err)
	}
	addr := km.GetAddress()
	account := &pb.Account{
		Address: addr,
		IsMiner: true,
		Ip:      "1.1.1.1:19000",
		Nonce:   5,
		PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
		}},
	}

	now := time.Unix(1_700_000_000, 0)
	tipHeight := uint64(100)
	fbBalance := big.NewInt(protocol.MinRuntimeFeeRaw * 10)
	claimAccept := false
	var claimsMu sync.Mutex
	var claimsSent []*pb.MinerEndpointClaim
	var submittedTxs []*pb.AnyTx

	makeWatcher := func(autoUpdate bool) *EndpointSelfHealWatcher {
		w := &EndpointSelfHealWatcher{
			chainID:         chainID,
			address:         addr,
			port:            "19000",
			autoUpdateChain: autoUpdate,
			keyMgr:          km,
			observedByPeer:  make(map[string]string),
			claimSeq:        100,
			nowFn:           func() time.Time { return now },
			getAccount:      func(string) (*pb.Account, error) { return account, nil },
			getFBBalance:    func(string) (*big.Int, error) { return fbBalance, nil },
			getTipHeight:    func() uint64 { return tipHeight },
			activePeers:     func() []string { return []string{"p1", "p2", "p3", "p4"} },
			sendClaim: func(_ context.Context, _ string, claim *pb.MinerEndpointClaim) error {
				claimsMu.Lock()
				claimsSent = append(claimsSent, claim)
				accept := claimAccept
				claimsMu.Unlock()
				if !accept {
					return errors.New("nat unreachable")
				}
				return nil
			},
			submitAndBcast: func(tx *pb.AnyTx) error {
				submittedTxs = append(submittedTxs, tx)
				return nil
			},
		}
		return w
	}

	                                                                                 
	w := makeWatcher(true)
	w.ObservePeerReport(types.NodeID("p1"), "1.0.0.1")
	w.ObservePeerReport(types.NodeID("p2"), "1.0.0.1")
	                              
	if acc, txSent := w.Tick(context.Background()); acc != 0 || txSent || len(claimsSent) != 0 {
		t.Fatalf("below quorum must not act: acc=%d tx=%v claims=%d", acc, txSent, len(claimsSent))
	}
	                                     
	w.ObservePeerReport(types.NodeID("p3"), "10.0.0.5")
	if acc, txSent := w.Tick(context.Background()); acc != 0 || txSent || len(claimsSent) != 0 {
		t.Fatalf("private IP must be ignored: acc=%d tx=%v claims=%d", acc, txSent, len(claimsSent))
	}
	w.ObservePeerReport(types.NodeID("p3"), "1.0.0.1")
	                                                             
	if acc, txSent := w.Tick(context.Background()); acc != 0 || txSent || len(claimsSent) != 0 {
		t.Fatalf("1st stable tick must wait for 2nd tick: acc=%d tx=%v claims=%d", acc, txSent, len(claimsSent))
	}
	                                                                                                        
	now = now.Add(6 * time.Second)
	if acc, txSent := w.Tick(context.Background()); acc != 0 || txSent || len(claimsSent) != 4 || len(submittedTxs) != 0 {
		t.Fatalf("NAT failure must never submit MinerInfoTx: acc=%d tx=%v claims=%d txs=%d", acc, txSent, len(claimsSent), len(submittedTxs))
	}

	                                                                                                
	account.Ip = "miner.example.com:19000"
	claimAccept = true
	now = now.Add(endpointHealClaimRenewInterval + time.Second)
	if acc, txSent := w.Tick(context.Background()); acc != 4 || txSent || len(submittedTxs) != 0 {
		t.Fatalf("hostname account.Ip must not be overwritten: acc=%d tx=%v txs=%d", acc, txSent, len(submittedTxs))
	}

	                                                                                                                      
	account.Ip = "1.1.1.1:19000"
	now = now.Add(endpointHealClaimRenewInterval + time.Second)
	if acc, txSent := w.Tick(context.Background()); acc != 4 || !txSent || len(submittedTxs) != 1 {
		t.Fatalf("expected auto MinerInfoTx submission: acc=%d tx=%v txs=%d", acc, txSent, len(submittedTxs))
	}
	tx := submittedTxs[0]
	if err := txverify.Verify(tx, chainID); err != nil {
		t.Fatalf("auto MinerInfoTx failed txverify: %v", err)
	}
	mtx := tx.GetMinerInfoTx()
	if mtx == nil || mtx.Endpoint != "1.0.0.1:19000" || mtx.Base.Nonce != 5 {
		t.Fatalf("unexpected MinerInfoTx: %+v", mtx)
	}
	mtx.Base.ExecutedHeight = tipHeight
	rawAcc, _ := proto.Marshal(account)
	state := map[string][]byte{keys.KeyAccount(addr): rawAcc}
	sv := vm.NewStateView(func(k string) ([]byte, error) { return state[k], nil }, nil)
	if _, rc, err := (&vm.MinerInfoTxHandler{}).DryRun(tx, sv); err != nil || rc == nil || rc.Status != "SUCCEED" {
		t.Fatalf("VM DryRun failed: rc=%+v err=%v", rc, err)
	}

	                                                                          
	now = now.Add(endpointHealClaimRenewInterval + time.Second)
	tipHeight += 10               
	if _, txSent := w.Tick(context.Background()); txSent || len(submittedTxs) != 1 {
		t.Fatalf("block cooldown must block duplicate MinerInfoTx")
	}

	                                                                              
	wDisabled := makeWatcher(false)
	wDisabled.advertiseAddr = "4.2.2.1:19000"
	wDisabled.Tick(context.Background())
	now = now.Add(6 * time.Second)
	if acc, txSent := wDisabled.Tick(context.Background()); acc != 4 || txSent || len(submittedTxs) != 1 {
		t.Fatalf("AutoUpdateMinerEndpoint=false must skip MinerInfoTx: acc=%d tx=%v", acc, txSent)
	}
}
