package main

import (
	"dex/assetid"
	"dex/config"
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestLocalMixTransferSchedule(t *testing.T) {
	start := time.Unix(1700000000, 0)
	const partitions = 20
	for _, rateSeconds := range []int64{1, 5, 60} {
		end := start.Add(time.Duration(rateSeconds) * time.Second)
		seen := make(map[time.Time]bool)
		for partition := 0; partition < partitions; partition++ {
			now := start
			for {
				now = now.Add(nextLocalTransferDelay(now, partition, partitions, rateSeconds))
				if now.After(end) {
					break
				}
				if seen[now] {
					t.Fatalf("two local transfers at %v", now)
				}
				seen[now] = true
			}
		}
		if len(seen) != simLocalTransferTarget {
			t.Fatalf("interval %ds has %d transfers, want %d", rateSeconds, len(seen), simLocalTransferTarget)
		}
	}
}

func TestLocalMixRequiresLocalFundedValidators(t *testing.T) {
	opts := runtimeOptions{BootstrapMode: "genesis", SimulatorInSingle: true, SimulatorPartitions: 4,
		ListenAddr: "127.0.0.1:16000", AdvertiseAddr: "127.0.0.1:16000"}
	genesis := &config.GenesisConfig{ChainID: 51520, Alloc: map[string]config.GenesisAlloc{}}
	peers := make([]PeerInfo, opts.SimulatorPartitions)
	for i := range peers {
		address := fmt.Sprintf("0x%040x", i+1)
		peers[i] = PeerInfo{Index: i, Address: address, IsMiner: true, AdvertiseAddr: fmt.Sprintf("127.0.0.1:%d", 16000+i)}
		genesis.Alloc[address] = config.GenesisAlloc{Balances: map[string]config.GenesisBalance{assetid.FB: {Balance: "3200000000"}}}
	}
	addresses, err := localSimulatorValidators(opts, peers, genesis)
	if err != nil || len(addresses) != len(peers) || addresses[2] != peers[2].Address {
		t.Fatalf("funded local validators: %v, %v", addresses, err)
	}
	genesis.ChainID = 50120
	if _, err := localSimulatorValidators(opts, peers, genesis); err != nil {
		t.Fatalf("local wallet validators: %v", err)
	}
	genesis.ChainID = 50121
	if _, err := localSimulatorValidators(opts, peers, genesis); err == nil {
		t.Fatal("accepted another chain")
	}
	genesis.ChainID = 50120
	peers[1].AdvertiseAddr = "198.51.100.8:16001"
	if _, err := localSimulatorValidators(opts, peers, genesis); err == nil {
		t.Fatal("accepted remote validator")
	}
	peers[1].AdvertiseAddr = "127.0.0.1:16001"
	delete(genesis.Alloc, peers[2].Address)
	if _, err := localSimulatorValidators(opts, peers, genesis); err == nil {
		t.Fatal("accepted unfunded validator")
	}
}

func TestLocalMixMarkets(t *testing.T) {
	profiles := buildSimTradingPairs(nil)
	slices.Reverse(profiles)                                                               
	markets, err := localSimulatorMarkets(profiles)
	if err != nil {
		t.Fatal(err)
	}
	want := [][2]string{
		{assetid.BTC, assetid.ETHUSDT}, {assetid.BTC, assetid.ETHUSDC},
		{assetid.TRX, assetid.ETHUSDT}, {assetid.TRX, assetid.ETHUSDC},
		{assetid.BTC, assetid.BASEUSDC}, {assetid.TRX, assetid.TRXUSDT},
		{assetid.ETH, assetid.ETHDAI}, {assetid.BNB, assetid.BNBUSDT},
	}
	if len(markets) != len(want) {
		t.Fatalf("selected %d markets, want %d", len(markets), len(want))
	}
	for i, pair := range markets {
		if [2]string{pair.BaseToken, pair.QuoteToken} != want[i] || !pair.hasValidEncoding() {
			t.Fatalf("invalid market or price profile at index %d: %+v", i, pair)
		}
	}
	if _, err := localSimulatorMarkets(markets[1:]); err == nil {
		t.Fatal("accepted missing lifecycle market")
	}
	if _, err := localSimulatorMarkets(markets[:len(markets)-1]); err == nil {
		t.Fatal("accepted missing steady market")
	}
}

func TestLocalMixSpotMarketDistribution(t *testing.T) {
	markets, err := localSimulatorMarkets(buildSimTradingPairs(nil))
	if err != nil {
		t.Fatal(err)
	}
	steady := markets[1:]
	for validators := 4; validators <= 20; validators++ {
		signers := make(map[string]int)
		groups := min(len(steady), validators/2)
		for id := range validators {
			assigned := localSimulatorSpotMarkets(steady, id, validators)
			if len(assigned) < len(steady)/groups || len(assigned) > (len(steady)+groups-1)/groups {
				t.Fatalf("%d validators, node %d watches %d markets", validators, id, len(assigned))
			}
			seen := make(map[string]bool)
			for _, pair := range assigned {
				key := pair.pairKey()
				if seen[key] || key == markets[0].pairKey() {
					t.Fatalf("%d validators, node %d received duplicate or dedicated market %s", validators, id, key)
				}
				seen[key] = true
				signers[key]++
			}
		}
		for _, pair := range steady {
			count := signers[pair.pairKey()]
			if count < 2 || count > (validators+groups-1)/groups {
				t.Fatalf("%d validators, market %s has %d distinct signers", validators, pair.pairKey(), count)
			}
		}
	}
}
