package sender

import (
	"fmt"
	"net/http"
	"testing"

	"dex/config"
	"dex/logs"
)

func TestConfiguredArchiveServeScalesAndPreservesPrivilegedReserve(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Sender.ArchiveServeConcurrency = 8
	cfg.Sender.ArchiveOrdinaryConcurrency = 4
	cfg.Sender.ArchiveProofConcurrency = 3
	cfg.Sender.LiveBlockServeConcurrency = 48

	sm := &SenderManager{cfg: cfg}
	var releases []func()
	defer func() {
		for _, rel := range releases {
			rel()
		}
	}()

	                                                               
	for i := 1; i <= 4; i++ {
		rel, ok := sm.AcquireServiceSyncServe(fmt.Sprintf("198.51.100.%d", i))
		if !ok {
			t.Fatalf("ordinary slot %d rejected unexpectedly", i)
		}
		releases = append(releases, rel)
	}
	if _, ok := sm.AcquireServiceSyncServe("198.51.100.5"); ok {
		t.Fatal("ordinary caller consumed privileged archive reserve")
	}

	                                                                                 
	for i := 10; i < 14; i++ {
		rel, ok := sm.AcquirePrivilegedArchiveServe(fmt.Sprintf("198.51.100.%d", i))
		if !ok {
			t.Fatalf("privileged reserve slot %d rejected unexpectedly", i)
		}
		releases = append(releases, rel)
	}
	if _, ok := sm.AcquirePrivilegedArchiveServe("198.51.100.14"); ok {
		t.Fatal("privileged caller exceeded total archive serve cap 8")
	}

	                                               
	if cap(sm.archiveProofSem) != 3 || cap(sm.liveBlockServeSem) != 48 {
		t.Fatalf("proof/live capacities = %d/%d, want 3/48", cap(sm.archiveProofSem), cap(sm.liveBlockServeSem))
	}
}

func TestSendQueueRespectsControlWorkerCount(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Sender.WorkerCount = 24
	cfg.Sender.ControlWorkerCount = 10
	cfg.Sender.QueueCapacity = 2000

	sq := NewSendQueue(cfg.Sender.WorkerCount, cfg.Sender.QueueCapacity, &http.Client{}, 0, "0xself", logs.NewNodeLogger("sq-test", 0), cfg)
	defer sq.Stop()

	if sq.controlWorkerCount != 10 || sq.dataWorkerCount != 14 {
		t.Fatalf("worker split = %d/%d, want 10/14", sq.controlWorkerCount, sq.dataWorkerCount)
	}
}
