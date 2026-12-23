package main

import (
	"context"
	"testing"

	"dex/assetid"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/utils"
)

func TestValidatorV11HeightBoundary(t *testing.T) {
	priv, _, _, pqAddr, err := utils.GenerateMLDSA65Key()
	if err != nil {
		t.Fatalf("GenerateMLDSA65Key: %v", err)
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{
			FromAddress: pqAddr,
			ChainId:     protocol.ProductionChainID,
			Nonce:       1,
			Fee:         "1000",
		},
		To:           pqAddr,
		TokenAddress: assetid.FB,
		Amount:       "100",
	}}}
	if _, err := txverify.SignWithMLDSA65(tx, priv); err != nil {
		t.Fatalf("SignWithMLDSA65: %v", err)
	}

	                                                            
	vPre := &TestValidator{ChainID: protocol.ProductionChainID, FinalizedHeight: func() uint64 { return protocol.ProductionV11ActivationHeight - 2 }}
	if err := vPre.CheckAnyTx(tx); err == nil {
		t.Fatal("expected v1.1 tx rejected before activation")
	}
	                                          
	vAt := &TestValidator{ChainID: protocol.ProductionChainID, FinalizedHeight: func() uint64 { return protocol.ProductionV11ActivationHeight - 1 }}
	if err := vAt.CheckAnyTx(tx); err != nil {
		t.Fatalf("expected v1.1 tx accepted at activation: %v", err)
	}
	                                           
	vMax := &TestValidator{ChainID: protocol.ProductionChainID, FinalizedHeight: func() uint64 { return ^uint64(0) }}
	if err := vMax.CheckAnyTx(tx); err == nil {
		t.Fatal("expected overflow height rejected")
	}
}

func TestNodeLauncherAndShutdownStopOrder(t *testing.T) {
	var calls []string
	node := &NodeInstance{
		ID:                 1,
		Logger:             logs.NewNodeLogger("stop-test", 1),
		OracleReporterStop: func() { calls = append(calls, "oracle") },
		Cancel:             func() { calls = append(calls, "cancel") },
	}
	launcher := &NodeLauncher{instance: node}
	if err := launcher.Stop(context.Background()); err != nil {
		t.Fatalf("launcher.Stop: %v", err)
	}
	if err := launcher.Stop(context.Background()); err != nil {
		t.Fatalf("second launcher.Stop: %v", err)
	}
	if len(calls) != 2 || calls[0] != "oracle" || calls[1] != "cancel" || node.OracleReporterStop != nil || node.Cancel != nil {
		t.Fatalf("unexpected launcher stop calls=%v oracleNil=%v cancelNil=%v", calls, node.OracleReporterStop == nil, node.Cancel == nil)
	}

	calls = nil
	node2 := &NodeInstance{
		ID:                 2,
		Logger:             logs.NewNodeLogger("stop-test", 2),
		OracleReporterStop: func() { calls = append(calls, "oracle") },
		Cancel:             func() { calls = append(calls, "cancel") },
	}
	shutdownAllNodes([]*NodeInstance{node2})
	if len(calls) != 2 || calls[0] != "oracle" || calls[1] != "cancel" || node2.OracleReporterStop != nil || node2.Cancel != nil {
		t.Fatalf("unexpected shutdownAllNodes calls=%v oracleNil=%v cancelNil=%v", calls, node2.OracleReporterStop == nil, node2.Cancel == nil)
	}
}
