package sender

import (
	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"fmt"
	"testing"
	"time"
)

func TestApplyMinerIPMapCannotOverrideVerifiedAccountEndpoint(t *testing.T) {
	dbManager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("discovery-routing-test", 0))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	dbManager.InitWriteQueue(128, time.Hour)
	t.Cleanup(func() { dbManager.Close() })

	const (
		address    = "miner-address"
		verifiedIP = "10.0.0.8:8443"
		attackerIP = "203.0.113.99:9443"
	)
	if err := dbManager.SaveAccount(&pb.Account{
		Address: address,
		Ip:      verifiedIP,
		IsMiner: true,
	}); err != nil {
		t.Fatalf("SaveAccount: %v", err)
	}
	if err := dbManager.ForceFlushHot(); err != nil {
		t.Fatalf("ForceFlushHot: %v", err)
	}

	sm := &SenderManager{
		dbManager:    dbManager,
		minerIPCache: make(map[string]string),
	}
	sm.SetMinerIP(address, verifiedIP)

	updated, err := sm.applyMinerIPMap(&pb.GetMinerIPMapResponse{
		Height:  10,
		Entries: []*pb.MinerIPEntry{{Address: address, Ip: attackerIP}},
	})
	if err != nil {
		t.Fatalf("applyMinerIPMap: %v", err)
	}
	if updated != 0 {
		t.Fatalf("unsigned redirect reported %d updates, want 0", updated)
	}
	if got := sm.LookupMinerIP(address); got != verifiedIP {
		t.Fatalf("unsigned discovery redirected verified miner: got %q want %q", got, verifiedIP)
	}

	sm.minerIPMu.RLock()
	cached := sm.minerIPCache[address]
	sm.minerIPMu.RUnlock()
	if cached != verifiedIP {
		t.Fatalf("route cache changed to unverified endpoint: got %q want %q", cached, verifiedIP)
	}
}

func TestApplyMinerIPMapOnlyCachesEndpointMatchingVerifiedState(t *testing.T) {
	dbManager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("discovery-routing-match-test", 0))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	dbManager.InitWriteQueue(128, time.Hour)
	t.Cleanup(func() { dbManager.Close() })

	const (
		address    = "miner-address"
		verifiedIP = "10.0.0.8:8443"
	)
	if err := dbManager.SaveAccount(&pb.Account{
		Address: address,
		Ip:      verifiedIP,
		IsMiner: true,
	}); err != nil {
		t.Fatalf("SaveAccount: %v", err)
	}
	if err := dbManager.ForceFlushHot(); err != nil {
		t.Fatalf("ForceFlushHot: %v", err)
	}

	sm := &SenderManager{
		dbManager:    dbManager,
		minerIPCache: map[string]string{address: "192.0.2.1:1"},
	}
	updated, err := sm.applyMinerIPMap(&pb.GetMinerIPMapResponse{
		Height:  10,
		Entries: []*pb.MinerIPEntry{{Address: address, Ip: verifiedIP}},
	})
	if err != nil {
		t.Fatalf("applyMinerIPMap: %v", err)
	}
	if updated != 1 {
		t.Fatalf("matching verified endpoint updates=%d want 1", updated)
	}
	if got := sm.LookupMinerIP(address); got != verifiedIP {
		t.Fatalf("verified endpoint was not restored: got %q want %q", got, verifiedIP)
	}
}

func TestBroadcastOracleReportIsolation(t *testing.T) {
	logger := logs.NewNodeLogger("oracle-broadcast-test", 0)
	mgr, err := db.NewManager(t.TempDir(), logger)
	if err != nil {
		t.Fatal(err)
	}
	mgr.InitWriteQueue(256, time.Millisecond)
	t.Cleanup(func() { mgr.Close() })

	const selfAddr = "0xself"
	for i := 0; i < 20; i++ {
		addr := fmt.Sprintf("0xminer%02d", i)
		if i == 0 {
			addr = selfAddr
		}
		if err := mgr.SaveAccount(&pb.Account{Address: addr, Ip: fmt.Sprintf("198.51.100.%d:19000", i+1), IsMiner: true, Index: uint64(i)}); err != nil {
			t.Fatal(err)
		}
		mgr.EnqueueSet(keys.KeyIndexToAccount(uint64(i)), keys.KeyAccount(addr))
		mgr.IndexMgr.Add(uint64(i))
	}
	if err := mgr.ForceFlushHot(); err != nil {
		t.Fatal(err)
	}
	mgr.InvalidateMinerCache()

	cfg := config.DefaultConfig()
	newIdleQueue := func() *SendQueue {
		return &SendQueue{
			cfg:           cfg,
			controlQueue:  newControlTaskQueue(128),
			dataChan:      make(chan *SendTask, 128),
			immediateChan: make(chan *SendTask, 128),
			stopChan:      make(chan struct{}),
			Logger:        logger,
			InflightMap:   map[string]int32{},
		}
	}
	sq := newIdleQueue()
	sm := &SenderManager{
		dbManager: mgr,
		address:   selfAddr,
		SendQueue: sq,
		cfg:       cfg,
		Logger:    logger,
	}

	selfTx := &pb.AnyTx{Content: &pb.AnyTx_OracleReportTx{OracleReportTx: &pb.OracleReportTx{
		Base: &pb.BaseMessage{FromAddress: selfAddr, TxId: "self-rep"}, Round: 100,
	}}}
	sm.BroadcastTx(selfTx)
	if gotC, gotD := sq.controlQueue.len(), len(sq.dataChan); gotC != 19 || gotD != 0 {
		t.Fatalf("self oracle broadcast control=%d data=%d, want 19/0", gotC, gotD)
	}

	sq2 := newIdleQueue()
	sm.SendQueue = sq2
	relayTx := &pb.AnyTx{Content: &pb.AnyTx_OracleReportTx{OracleReportTx: &pb.OracleReportTx{
		Base: &pb.BaseMessage{FromAddress: "0xpeer", TxId: "relay-rep"}, Round: 100,
	}}}
	sm.BroadcastTx(relayTx)
	if gotC, gotD := sq2.controlQueue.len(), len(sq2.dataChan); gotC != 0 || gotD != cfg.Sender.TxGossipFanout {
		t.Fatalf("relay oracle broadcast control=%d data=%d, want 0/%d", gotC, gotD, cfg.Sender.TxGossipFanout)
	}
}

func TestBroadcastControlPlaneTxSelfVsRelayAndMaxRetries(t *testing.T) {
	logger := logs.NewNodeLogger("test-ctrl-iso", 0)
	mgr, err := db.NewManager(t.TempDir(), logger)
	if err != nil {
		t.Fatal(err)
	}
	mgr.InitWriteQueue(256, time.Millisecond)
	t.Cleanup(func() { mgr.Close() })

	selfAddr := "0xself"
	for i := 0; i < 25; i++ {
		addr := fmt.Sprintf("0xminer%d", i)
		if i == 0 {
			addr = selfAddr
		}
		if err := mgr.SaveAccount(&pb.Account{Address: addr, Ip: fmt.Sprintf("198.51.101.%d:19000", i+1), IsMiner: true, Index: uint64(i)}); err != nil {
			t.Fatal(err)
		}
		mgr.EnqueueSet(keys.KeyIndexToAccount(uint64(i)), keys.KeyAccount(addr))
		mgr.IndexMgr.Add(uint64(i))
	}
	if err := mgr.ForceFlushHot(); err != nil {
		t.Fatal(err)
	}
	mgr.InvalidateMinerCache()

	cfg := config.DefaultConfig()
	cfg.Sender.ControlMaxRetries = 5                                                                 
	newIdleQueue := func() *SendQueue {
		return &SendQueue{
			cfg:           cfg,
			controlQueue:  newControlTaskQueue(128),
			dataChan:      make(chan *SendTask, 128),
			immediateChan: make(chan *SendTask, 128),
			stopChan:      make(chan struct{}),
			Logger:        logger,
			InflightMap:   map[string]int32{},
		}
	}
	sm := &SenderManager{dbManager: mgr, address: selfAddr, cfg: cfg, Logger: logger}

	for _, tc := range []struct {
		name string
		tx   *pb.AnyTx
	}{
		{"self_cert", &pb.AnyTx{Content: &pb.AnyTx_CertSignTx{CertSignTx: &pb.CertSignTx{Base: &pb.BaseMessage{FromAddress: selfAddr, TxId: "sc"}}}}},
		{"self_oracle", &pb.AnyTx{Content: &pb.AnyTx_OracleReportTx{OracleReportTx: &pb.OracleReportTx{Base: &pb.BaseMessage{FromAddress: selfAddr, TxId: "so"}, Round: 1}}}},
	} {
		sq := newIdleQueue()
		sm.SendQueue, sm.txGossip = sq, nil
		sm.BroadcastTx(tc.tx)
		if gotC, gotD := sq.controlQueue.len(), len(sq.dataChan); gotC != controlPlaneSelfFanout || gotD != 0 {
			t.Fatalf("%s: control=%d data=%d, want %d/0", tc.name, gotC, gotD, controlPlaneSelfFanout)
		}
		for e := sq.controlQueue.tasks.Front(); e != nil; e = e.Next() {
			task := e.Value.(*SendTask)
			if task.Priority != PriorityControl || task.MaxRetries != 0 {
				t.Fatalf("%s: priority=%v maxRetries=%d, want PriorityControl/0", tc.name, task.Priority, task.MaxRetries)
			}
		}
	}

	relays := []*pb.AnyTx{
		{Content: &pb.AnyTx_CertSignTx{CertSignTx: &pb.CertSignTx{Base: &pb.BaseMessage{FromAddress: "0xpeer", TxId: "rc"}}}},
		{Content: &pb.AnyTx_FrostGuardianSignatureTx{FrostGuardianSignatureTx: &pb.FrostGuardianSignatureTx{Base: &pb.BaseMessage{FromAddress: "0xpeer", TxId: "rg"}}}},
		{Content: &pb.AnyTx_OracleReportTx{OracleReportTx: &pb.OracleReportTx{Base: &pb.BaseMessage{FromAddress: "0xpeer", TxId: "ro"}, Round: 1}}},
	}
	for _, tx := range relays {
		                                                                                           
		sq := newIdleQueue()
		sm.SendQueue, sm.txGossip = sq, nil
		sm.BroadcastTx(tx)
		if gotC, gotD := sq.controlQueue.len(), len(sq.dataChan); gotC != 0 || gotD != cfg.Sender.TxGossipFanout {
			t.Fatalf("relay %s fallback: control=%d data=%d, want 0/%d", tx.GetTxId(), gotC, gotD, cfg.Sender.TxGossipFanout)
		}
		for len(sq.dataChan) > 0 {
			task := <-sq.dataChan
			if task.Priority != PriorityData || task.MaxRetries != 0 {
				t.Fatalf("relay %s fallback: priority=%v maxRetries=%d, want PriorityData/0", tx.GetTxId(), task.Priority, task.MaxRetries)
			}
		}
		                                                                                       
		sq2 := newIdleQueue()
		batcher := newTxGossipBatcher(sm)
		sm.SendQueue, sm.txGossip = sq2, batcher
		sm.BroadcastTx(tx)
		if sq2.controlQueue.len() != 0 || len(sq2.dataChan) != 0 || len(batcher.in) != 1 {
			t.Fatalf("relay %s batcher: control=%d data=%d batcher=%d, want 0/0/1", tx.GetTxId(), sq2.controlQueue.len(), len(sq2.dataChan), len(batcher.in))
		}
	}
}
