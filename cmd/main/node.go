package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/mldsa"
	"crypto/subtle"
	"crypto/tls"
	"dex/arbitrage"
	"dex/assetid"
	"dex/certchain"
	"dex/config"
	"dex/consensus"
	"dex/db"
	frostrt "dex/frost/runtime"
	"dex/handlers"
	"dex/interfaces"
	"dex/keys"
	"dex/lifecycle"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/sender"
	"dex/txpool"
	"dex/txverify"
	"dex/types"
	"dex/utils"
	"dex/vm"
	"dex/witness"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
	"google.golang.org/protobuf/proto"
)

                           
type NodeInstance struct {
	startCertSigning            func()
	observerReplayFromGenesis   bool
	ID                          int
	KeyManager                  *utils.KeyManager
	PQPrivateKey                *mldsa.PrivateKey
	TxSigner                    txverify.AccountTxSigner
	ArbitrageKeyManager         *utils.KeyManager
	ArbitrageAddress            string
	Address                     string
	Port                        string
	ListenAddr                  string
	AdvertiseAddr               string
	KeystorePath                string
	LocalMinerRPC               *http.Server
	DataPath                    string
	Server                      *http.Server                   
	HTTP3Server                 *http3.Server                      
	PProfServer                 *http.Server                                     
	EnableDebugAPI              bool
	EnableOperatorControlAPI    bool
	EnablePprof                 bool
	PprofBind                   string
	ServerConfig                config.ServerConfig
	ConsensusManager            *consensus.ConsensusNodeManager
	DBManager                   *db.Manager
	Cancel                      context.CancelFunc
	TxPool                      *txpool.TxPool
	SenderManager               *sender.SenderManager
	HandlerManager              *handlers.HandlerManager
	FrostRuntime                *frostrt.Manager                                                  
	FrostWrapKey                []byte                                                                                       
	FrostGenesisSharesDir       string                                                                                                    
	FrostPlaintextGenesisShares bool                                                                                    
	NetworkChainID              uint64                                                                        
	FrostPeerManifestDigest     []byte                                                                         
	WitnessService              *witness.Service                           
	OracleReporterStop          func()                                                                              
	EventsHub                   *eventsHub                                                                 
	Emergency                   *lifecycle.EmergencyStop                                                                
	Logger                      logs.Logger
}

type statusCodeRecorder struct {
	http.ResponseWriter
	statusCode int
}

                                                                            
                                                                             
                                                                
func requireExplorerServiceToken(next http.HandlerFunc) http.HandlerFunc {
	want := config.ExplorerServiceToken()
	return func(w http.ResponseWriter, r *http.Request) {
		serviceOK := strings.EqualFold(strings.TrimSpace(r.Header.Get(config.ExplorerServiceHeader)), "explorer")
		got := strings.TrimSpace(r.Header.Get(config.ExplorerServiceTokenHeader))
		tokenOK := want != "" && len(got) == len(want) && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
		if !serviceOK || !tokenOK {
			http.Error(w, "explorer service authentication required", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

func buildCertSignTx(address string, checkpointHeight uint64, signerIndex uint32, digest, blsSignature []byte, keyManager *utils.KeyManager) (*pb.AnyTx, error) {
	if keyManager == nil {
		return nil, fmt.Errorf("missing key manager")
	}
	return buildCertSignTxWithSigner(0, address, checkpointHeight, signerIndex, digest, blsSignature, txverify.NewSecp256k1TxSigner(keyManager))
}

func buildCertSignTxWithSigner(chainID uint64, address string, checkpointHeight uint64, signerIndex uint32, digest, blsSignature []byte, txSigner txverify.AccountTxSigner) (*pb.AnyTx, error) {
	if txSigner == nil {
		return nil, fmt.Errorf("missing tx signer")
	}
	if address == "" {
		address = txSigner.Address()
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_CertSignTx{CertSignTx: &pb.CertSignTx{
		Base: &pb.BaseMessage{
			FromAddress: address,
			                                                                                          
			Nonce:   checkpointHeight,
			Fee:     "1000",
			ChainId: chainID,
		},
		CheckpointHeight: checkpointHeight,
		SignerIndex:      signerIndex,
		BlsSignature:     append([]byte(nil), blsSignature...),
		CheckpointDigest: append([]byte(nil), digest...),
	}}}
	if _, err := txSigner.SignAnyTx(tx); err != nil {
		return nil, err
	}
	return tx, nil
}

                                                                                                                    
                                                                                                                         
func signAndVerifyCertDigest(chainID, checkpointHeight uint64, digest, expectedPubBytes []byte, keyMgr *utils.KeyManager) ([]byte, error) {
	if keyMgr == nil || !keyMgr.HasPrivateKey() {
		return nil, fmt.Errorf("missing key manager")
	}
	switch signerAlgo := protocol.CertSignerSignAlgo(chainID, checkpointHeight); signerAlgo {
	case pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2:
		blsSig, err := keyMgr.SignBLS(digest)
		if err != nil {
			return nil, fmt.Errorf("sign BN256 checkpoint digest: %w", err)
		}
		myPub, err := utils.DeserializePublicKey(expectedPubBytes)
		if err != nil {
			return nil, fmt.Errorf("deserialize own BN256 pubKey: %w", err)
		}
		if err := utils.BLSVerifySignature(myPub, string(digest), blsSig); err != nil {
			return nil, fmt.Errorf("pre-verify BN256 signature failed: %w", err)
		}
		return blsSig, nil
	case pb.SignAlgo_SIGN_ALGO_BLS12381_G2:
		localPK96 := keyMgr.GetBLS12381PublicKeyBytes()
		if len(localPK96) != utils.BLS12381PublicKeySize {
			return nil, fmt.Errorf("local BLS12-381 public key unavailable")
		}
		if len(expectedPubBytes) == 0 || !bytes.Equal(expectedPubBytes, localPK96) {
			return nil, fmt.Errorf("pending signer BLS12-381 public key does not match local key")
		}
		blsSig, err := keyMgr.SignBLS12381(digest, utils.DSTBLS12381CertChain)
		if err != nil {
			return nil, fmt.Errorf("sign BLS12-381 checkpoint digest: %w", err)
		}
		if err := utils.BLS12381Verify(localPK96, digest, blsSig, utils.DSTBLS12381CertChain); err != nil {
			return nil, fmt.Errorf("pre-verify BLS12-381 signature failed: %w", err)
		}
		return blsSig, nil
	default:
		return nil, fmt.Errorf("unsupported cert signer algorithm: %v", signerAlgo)
	}
}

func handleCertDigestReady(
	chainID uint64,
	address string,
	cpHeight uint64,
	digest []byte,
	signerIndex uint32,
	isActive bool,
	getPendingMiner func(uint64, string) ([]byte, uint32, bool),
	keyMgr *utils.KeyManager,
	submitTx func(*pb.AnyTx) error,
	broadcastTx func(*pb.AnyTx),
) {
	handleCertDigestReadyWithSigner(chainID, address, cpHeight, digest, signerIndex, isActive, getPendingMiner, keyMgr, txverify.NewSecp256k1TxSigner(keyMgr), submitTx, broadcastTx)
}

func handleCertDigestReadyWithSigner(
	chainID uint64,
	address string,
	cpHeight uint64,
	digest []byte,
	signerIndex uint32,
	isActive bool,
	getPendingMiner func(uint64, string) ([]byte, uint32, bool),
	keyMgr *utils.KeyManager,
	txSigner txverify.AccountTxSigner,
	submitTx func(*pb.AnyTx) error,
	broadcastTx func(*pb.AnyTx),
) {
	if !isActive || submitTx == nil || keyMgr == nil || txSigner == nil || getPendingMiner == nil {
		return
	}
	myPubBytes, expectedIndex, found := getPendingMiner(cpHeight, address)
	if !found || expectedIndex != signerIndex {
		logs.Warn("[CertChain] Auto-sign context disappeared: checkpoint=%d signer=%d", cpHeight, signerIndex)
		return
	}
	blsSig, err := signAndVerifyCertDigest(chainID, cpHeight, digest, myPubBytes, keyMgr)
	if err != nil {
		logs.Error("[CertChain] Auto-sign/pre-verify failed (signer=%d cp=%d): %v", signerIndex, cpHeight, err)
		return
	}
	anyTx, signErr := buildCertSignTxWithSigner(chainID, address, cpHeight, signerIndex, digest, blsSig, txSigner)
	if signErr != nil {
		logs.Warn("[CertChain] Auto-sign tx failed: %v", signErr)
		return
	}
	if err := submitTx(anyTx); err != nil {
		logs.Debug("[CertChain] Auto-submit CertSignTx failed: %v", err)
	} else {
		logs.Info("[CertChain] Auto-submitted CertSignTx for checkpoint %d (signer=%d)", cpHeight, signerIndex)
	}
	                                                                                                
	if broadcastTx != nil {
		broadcastTx(anyTx)
	}
}

const bls12381AutoRegisterCooldownBlocks uint64 = 5

func safePreservedMinerEndpoint(raw string) string {
	ep := strings.TrimSpace(raw)
	if ep == "" {
		return ""
	}
	host, _, err := net.SplitHostPort(ep)
	if err != nil {
		return ""
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return ""
	}
	if strings.EqualFold(host, "localhost") {
		return ""
	}
	return ep
}

                                                                                                           
func buildBLS12381MinerInfoTx(chainID uint64, account *pb.Account, keyMgr *utils.KeyManager) (*pb.AnyTx, error) {
	return buildBLS12381MinerInfoTxWithSigner(chainID, account, keyMgr, txverify.NewSecp256k1TxSigner(keyMgr))
}

                                                                                                                         
func buildBLS12381MinerInfoTxWithSigner(chainID uint64, account *pb.Account, keyMgr *utils.KeyManager, txSigner txverify.AccountTxSigner) (*pb.AnyTx, error) {
	if chainID == 0 || account == nil || keyMgr == nil || !keyMgr.HasPrivateKey() || txSigner == nil {
		return nil, fmt.Errorf("missing BLS12-381 auto-register dependencies")
	}
	addr := txSigner.Address()
	if addr == "" {
		return nil, fmt.Errorf("missing tx signer address")
	}
	if account.Address != "" && account.Address != addr {
		return nil, fmt.Errorf("account address %s does not match local key %s", account.Address, addr)
	}
	pk96 := keyMgr.GetBLS12381PublicKeyBytes()
	if len(pk96) != utils.BLS12381PublicKeySize {
		return nil, fmt.Errorf("local BLS12-381 public key unavailable")
	}
	pop, err := keyMgr.SignBLS12381PoP(chainID, addr)
	if err != nil {
		return nil, fmt.Errorf("sign BLS12-381 PoP: %w", err)
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_MinerInfoTx{MinerInfoTx: &pb.MinerInfoTx{
		Base: &pb.BaseMessage{
			FromAddress: addr,
			Nonce:       account.Nonce,
			Fee:         strconv.FormatInt(protocol.MinRuntimeFeeRaw, 10),
			ChainId:     chainID,
		},
		Endpoint:          safePreservedMinerEndpoint(account.Ip),
		Bls12381PublicKey: pk96,
		Bls12381Proof:     pop,
	}}}
	if _, err := txSigner.SignAnyTx(tx); err != nil {
		return nil, fmt.Errorf("sign BLS12-381 MinerInfoTx: %w", err)
	}
	return tx, nil
}

                                                                                                       
                                                                                         
type bls12381AutoRegistrar struct {
	chainID       uint64
	address       string
	keyMgr        *utils.KeyManager
	txSigner      txverify.AccountTxSigner
	localPK96     []byte
	getAccount    func(string) (*pb.Account, error)
	isMinerInLive func(string) bool
	submitTx      func(*pb.AnyTx) error
	broadcastTx   func(*pb.AnyTx)

	done             atomic.Bool
	mu               sync.Mutex
	submittedOnce    bool
	lastSubmitHeight uint64
}

func newBLS12381AutoRegistrar(
	chainID uint64,
	address string,
	keyMgr *utils.KeyManager,
	getAccount func(string) (*pb.Account, error),
	isMinerInLive func(string) bool,
	submitTx func(*pb.AnyTx) error,
	broadcastTx func(*pb.AnyTx),
) *bls12381AutoRegistrar {
	return newBLS12381AutoRegistrarWithSigner(chainID, address, keyMgr, txverify.NewSecp256k1TxSigner(keyMgr), getAccount, isMinerInLive, submitTx, broadcastTx)
}

func newBLS12381AutoRegistrarWithSigner(
	chainID uint64,
	address string,
	keyMgr *utils.KeyManager,
	txSigner txverify.AccountTxSigner,
	getAccount func(string) (*pb.Account, error),
	isMinerInLive func(string) bool,
	submitTx func(*pb.AnyTx) error,
	broadcastTx func(*pb.AnyTx),
) *bls12381AutoRegistrar {
	var pk96 []byte
	if keyMgr != nil {
		pk96 = keyMgr.GetBLS12381PublicKeyBytes()
	}
	if txSigner == nil && keyMgr != nil {
		txSigner = txverify.NewSecp256k1TxSigner(keyMgr)
	}
	return &bls12381AutoRegistrar{
		chainID:       chainID,
		address:       address,
		keyMgr:        keyMgr,
		txSigner:      txSigner,
		localPK96:     pk96,
		getAccount:    getAccount,
		isMinerInLive: isMinerInLive,
		submitTx:      submitTx,
		broadcastTx:   broadcastTx,
	}
}

func (r *bls12381AutoRegistrar) Done() bool { return r == nil || r.done.Load() }

func finalizedHeightFromEvent(ev interfaces.Event) uint64 {
	if ev == nil {
		return 0
	}
	switch d := ev.Data().(type) {
	case *types.Block:
		if d != nil {
			return d.Header.Height
		}
	case *pb.Block:
		if d != nil && d.Header != nil {
			return d.Header.Height
		}
	}
	return 0
}

func (r *bls12381AutoRegistrar) OnFinalizedEvent(ev interfaces.Event) {
	if r == nil || r.done.Load() {
		return
	}
	h := finalizedHeightFromEvent(ev)
	if h == 0 || !protocol.BLS12381PhaseAActive(r.chainID, h) {
		return
	}
	go func() {
		_, _ = r.TrySubmit(h)
	}()
}

                                                                                                              
func (r *bls12381AutoRegistrar) TrySubmit(finalizedHeight uint64) (bool, error) {
	if r == nil || r.done.Load() || !protocol.BLS12381PhaseAActive(r.chainID, finalizedHeight) {
		return false, nil
	}
	if r.keyMgr == nil || !r.keyMgr.HasPrivateKey() || len(r.localPK96) != utils.BLS12381PublicKeySize || r.getAccount == nil || r.submitTx == nil {
		return false, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done.Load() {
		return false, nil
	}
	account, err := r.getAccount(r.address)
	if err != nil || account == nil {
		return false, err
	}
	if existing := account.GetPublicKeys().GetKeys()[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)]; len(existing) > 0 {
		if bytes.Equal(existing, r.localPK96) {
			r.done.Store(true)
			return false, nil
		}
		logs.Error("[BLS12-381] Account %s already bound to a different BLS12-381 public key; stopping auto-register", r.address)
		r.done.Store(true)
		return false, fmt.Errorf("account %s bound to a different BLS12-381 public key", r.address)
	}
	isMiner := account.IsMiner || (r.isMinerInLive != nil && r.isMinerInLive(r.address))
	if !isMiner {
		return false, nil
	}
	if r.submittedOnce && finalizedHeight < r.lastSubmitHeight+bls12381AutoRegisterCooldownBlocks {
		return false, nil
	}
	txSigner := r.txSigner
	if txSigner == nil {
		txSigner = txverify.NewSecp256k1TxSigner(r.keyMgr)
	}
	tx, err := buildBLS12381MinerInfoTxWithSigner(r.chainID, account, r.keyMgr, txSigner)
	if err != nil {
		logs.Warn("[BLS12-381] Build auto-register MinerInfoTx failed: %v", err)
		return false, err
	}
	r.submittedOnce = true
	r.lastSubmitHeight = finalizedHeight
	if err := r.submitTx(tx); err != nil {
		logs.Debug("[BLS12-381] Auto-submit MinerInfoTx failed at height %d: %v", finalizedHeight, err)
	} else {
		logs.Info("[BLS12-381] Auto-submitted MinerInfoTx for %s at height %d (nonce=%d)", r.address, finalizedHeight, account.Nonce)
	}
	if r.broadcastTx != nil {
		r.broadcastTx(tx)
	}
	return true, nil
}

func (r *statusCodeRecorder) WriteHeader(code int) {
	r.statusCode = code
	r.ResponseWriter.WriteHeader(code)
}

                                                                                
                                                         
func (r *statusCodeRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := r.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, errors.New("hijack not supported by underlying ResponseWriter")
}

                                                                                    
func (r *statusCodeRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *statusCodeRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

                                                                              
                                              
func wrapHandlerWithLatencyMetrics(node *NodeInstance, mux *http.ServeMux, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusCodeRecorder{ResponseWriter: w, statusCode: http.StatusOK}
		next.ServeHTTP(rec, r)

		if node == nil || node.HandlerManager == nil || node.HandlerManager.Stats == nil {
			return
		}
		routeID := handlers.CanonicalRouteID(mux, r)
		metric := "handler" + routeID
		if rec.statusCode >= 500 {
			metric += ".5xx"
		}
		node.HandlerManager.Stats.RecordLatency(metric, time.Since(start))
	})
}

                                                                                                                       
                                                                                                                                        
func validatePQMinerOnChainKeys(dbManager *db.Manager, pqAddr string, keyMgr *utils.KeyManager) error {
	if dbManager == nil || keyMgr == nil || !protocol.IsCanonicalPQAddress(pqAddr) {
		return nil
	}
	var acc *pb.Account
	if raw, exists, err := dbManager.GetState(keys.KeyAccount(pqAddr)); err != nil {
		return fmt.Errorf("read pq1 miner account %s from state: %w", pqAddr, err)
	} else if exists && len(raw) > 0 {
		acc = &pb.Account{}
		if err := proto.Unmarshal(raw, acc); err != nil {
			return fmt.Errorf("decode pq1 miner account %s: %w", pqAddr, err)
		}
	} else if loaded, err := dbManager.GetAccount(pqAddr); err == nil && loaded != nil {
		acc = loaded
	}
	return validatePQMinerOnChainAccount(pqAddr, acc, keyMgr)
}

func validatePQMinerOnChainAccount(pqAddr string, acc *pb.Account, keyMgr *utils.KeyManager) error {
	if acc == nil || !acc.IsMiner || keyMgr == nil {
		return nil
	}
	pubKeys := acc.GetPublicKeys().GetKeys()
	gotSecp := pubKeys[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)]
	wantSecp := keyMgr.PublicKeyBytes()
	if !bytes.Equal(gotSecp, wantSecp) {
		return fmt.Errorf("pq1 miner %s on-chain secp256k1 public key does not match local KeyManager", pqAddr)
	}
	gotBLS := pubKeys[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)]
	wantBLS := keyMgr.GetBLS12381PublicKeyBytes()
	if !bytes.Equal(gotBLS, wantBLS) {
		return fmt.Errorf("pq1 miner %s on-chain BLS12-381 public key does not match local KeyManager", pqAddr)
	}
	return nil
}

                        
func initializeNode(node *NodeInstance, cfg *config.Config, chainID uint64) error {
	node.ServerConfig = cfg.Server
	if chainID == 0 {
		chainID = config.DefaultChainID
	}
	node.NetworkChainID = chainID
	defer func() { node.ArbitrageKeyManager = nil }()
	                                                                            
	keyMgr := node.KeyManager
	if keyMgr == nil || !keyMgr.HasPrivateKey() {
		return fmt.Errorf("node runtime identity is missing")
	}
	if node.TxSigner == nil {
		if node.PQPrivateKey != nil {
			signer, err := txverify.NewMLDSA65TxSigner(node.PQPrivateKey)
			if err != nil {
				return fmt.Errorf("initialize PQ tx signer: %w", err)
			}
			node.TxSigner = signer
		} else {
			node.TxSigner = txverify.NewSecp256k1TxSigner(keyMgr)
		}
	}
	node.Address = node.TxSigner.Address()
	var arbitrageKeyMgr *utils.KeyManager
	if cfg.Arbitrage.Enabled {
		if node.ArbitrageKeyManager == nil || !node.ArbitrageKeyManager.HasPrivateKey() {
			return fmt.Errorf("arbitrage is enabled but its runtime private key is missing")
		}
		arbitrageKeyMgr = node.ArbitrageKeyManager
		derivedAddress := arbitrageKeyMgr.GetAddress()
		if node.ArbitrageAddress != "" && node.ArbitrageAddress != derivedAddress {
			return fmt.Errorf("arbitrage private key derives %s, not runtime address %s", derivedAddress, node.ArbitrageAddress)
		}
		if err := validateIndependentArbitrageAddress(node.Address, derivedAddress); err != nil {
			return err
		}
		node.ArbitrageAddress = derivedAddress
	} else if node.ArbitrageKeyManager != nil || strings.TrimSpace(node.ArbitrageAddress) != "" {
		return fmt.Errorf("arbitrage identity supplied while arbitrage is disabled")
	}

	                                                      
	utils.Port = node.Port

	                        
	dbManager, err := db.NewManagerWithConfig(node.DataPath, node.Logger, cfg)
	if err != nil {
		return fmt.Errorf("failed to init db: %v", err)
	}
	node.DBManager = dbManager
	if node.PQPrivateKey != nil {
		if err := validatePQMinerOnChainKeys(dbManager, node.Address, keyMgr); err != nil {
			dbManager.Close()
			return err
		}
	}
	if node.observerReplayFromGenesis {
		if err := checkObserverAccount(dbManager.GetState, node.Address); err != nil {
			dbManager.Close()
			return err
		}
		node.Logger.Info("[Explorer] Local observer replays verified finalized blocks for indexed history")
	}

	                              
	maxBatchSize := cfg.Database.MaxBatchSize
	if maxBatchSize <= 0 {
		maxBatchSize = 1000
	}
	flushInterval := cfg.Database.FlushInterval
	if flushInterval <= 0 {
		flushInterval = 500 * time.Millisecond
	}
	dbManager.InitWriteQueue(maxBatchSize, flushInterval)

	                                                              
	startupHeight, _, err := dbManager.GetFinalizedStateHeight()
	if err != nil {
		return fmt.Errorf("load finalized height for transaction admission: %w", err)
	}
	var validatorConsensus atomic.Pointer[consensus.ConsensusNodeManager]
	validator := &TestValidator{ChainID: chainID, FinalizedHeight: func() uint64 {
		if manager := validatorConsensus.Load(); manager != nil {
			_, height := manager.GetLastAccepted()
			return height
		}
		return startupHeight
	}}

	                                                                            
	if node.Emergency == nil {
		node.Emergency = lifecycle.New()
	}

	                                                   
	txPool, err := txpool.NewTxPoolWithConfig(dbManager, validator, node.Address, node.Logger, cfg)
	if err != nil {
		return fmt.Errorf("failed to create TxPool: %v", err)
	}
	txPool.SetEmergencyStop(node.Emergency)
	if err := txPool.Start(); err != nil {
		return fmt.Errorf("failed to start TxPool: %v", err)
	}
	node.TxPool = txPool

	                                                                                 
	                                                                                    
	senderManager := sender.NewSenderManager(dbManager, node.Address, node.ListenAddr, txPool, node.ID, node.Logger, cfg)
	endpointOverrides := sender.NewMinerEndpointOverrideStore()
	senderManager.SetMinerEndpointOverrides(endpointOverrides)
	node.SenderManager = senderManager
	txPool.SetRebroadcast(senderManager.BroadcastTx)
	if cfg.ExplorerObserver {
		if err := senderManager.ConfigureObserverSyncPeers(os.Getenv("DEX_OBSERVER_SYNC_PINS_FILE")); err != nil {
			return fmt.Errorf("configure observer sync peers: %w", err)
		}
	}
	if protocol.IsCanonicalPQAddress(node.Address) {
		node.Logger.Info("[ServicePeer] pq1 矿工 %s 暂未接入 secp256k1 service peer 数据面，跳过", node.Address)
	} else if err := senderManager.ConfigureServiceIdentity(keyMgr, node.AdvertiseAddr, chainID); err != nil {
		                                                                       
		                                                                         
		                                                    
		node.Logger.Info("[ServicePeer] public service role unavailable for %s: %v", node.AdvertiseAddr, err)
	} else {
		node.Logger.Info("[ServicePeer] public service role configured: endpoint=%s", node.AdvertiseAddr)
	}

	                                                                                                      
	consCfg := nodeConsensusConfig(cfg, node.observerReplayFromGenesis)

	                     
	packetLossRate := cfg.Network.PacketLossRate
	minLatency := cfg.Network.MinLatency
	maxLatency := cfg.Network.MaxLatency

	consensusManager, err := consensus.InitConsensusManagerWithSimulation(
		types.NodeID(node.Address),
		dbManager,
		consCfg,
		senderManager,
		txPool,
		node.Logger,
		packetLossRate,
		minLatency,
		maxLatency,
		cfg,
	)
	if err != nil {
		return fmt.Errorf("failed to initialize consensus manager: %w", err)
	}
	consensusManager.SetLocalIdentity(keyMgr, node.Address)
	                                                                          
	                                                                 
	consensusManager.SetServicePeerStore(senderManager.ServicePeerStore())
	consensusManager.SetMinerEndpointOverrides(endpointOverrides)
	                                                                            
	                                                                            
	                         
	senderManager.SetFinalizedBlockLookup(consensusManager)
	consensusManager.SetEmergencyStop(node.Emergency)                                           
	node.ConsensusManager = consensusManager
	validatorConsensus.Store(consensusManager)
	txPool.SetSyncPressureReader(consensusManager)

	                                                                           
	if consensusManager != nil && consensusManager.Node != nil {
		if rs, ok := consensusManager.Node.GetBlockStore().(*consensus.RealBlockStore); ok {
			node.WitnessService = rs.GetWitnessService()
		}
	}

	                                                                                                                                
	                                                                                                             
	                                                                          
	                                                                             
	                           
	livenessTracker := liveness.NewTracker(cfg.Liveness)
	livenessTracker.SetStore(dbManager)
	livenessReporter := liveness.NewLocalReporter(livenessTracker)
	consensusManager.SetLivenessTracker(livenessTracker)
	consensusManager.SetLivenessReporter(livenessReporter)
	if consensusManager.Node != nil {
		if rs, ok := consensusManager.Node.GetBlockStore().(*consensus.RealBlockStore); ok {
			if exec := rs.GetExecutor(); exec != nil {
				exec.SetNetworkChainID(chainID)
				exec.LivenessTracker = livenessTracker

				                                                                               
				                                                                                     
				if cfg.Arbitrage.Enabled {
					if arbitrageKeyMgr == nil || arbitrageKeyMgr.GetAddress() == "" {
						return fmt.Errorf("initialize proposer arbitrage machine: independent arbitrage signer is unavailable")
					}
					arbCfg := cfg.Arbitrage
					arbCfg.ChainID = chainID
					machine, arbErr := arbitrage.NewMachine(
						arbCfg,
						dbManager,
						arbitrageKeyMgr.GetAddress(),
						func(tx *pb.AnyTx) (string, error) {
							return txverify.SignWithKeyManager(tx, arbitrageKeyMgr)
						},
						node.Logger,
					)
					if arbErr != nil {
						return fmt.Errorf("initialize proposer arbitrage machine: %w", arbErr)
					}
					consensusManager.SetPrivateTxProvider(machine)
					consensusManager.SetProposalPreflight(consensus.NewVMProposalPreflight(exec))
					logs.Info("[Arbitrage] Enabled proposer-private dynamic spot arbitrage account=%s miner=%s from VM-projected txpool prefixes", arbitrageKeyMgr.GetAddress(), node.Address)
				}

				                                                                            
				certCfg := certchain.DefaultConfig()
				stateCheckpointEvery := cfg.Database.StateDB.CheckpointEvery
				if stateCheckpointEvery == 0 {
					stateCheckpointEvery = certCfg.CheckpointInterval
				}
				if stateCheckpointEvery != certCfg.CheckpointInterval {
					logs.Warn("[Config] StateDB CheckpointEvery=%d differs from CertChain CheckpointInterval=%d; cert-height snapshots are forced, but mixed checkpoint cadences can shrink or skew the retained height window", stateCheckpointEvery, certCfg.CheckpointInterval)
				}
				certTracker := certchain.NewTracker(certCfg)
				certTracker.SetStore(dbManager)
				exec.CertChainTracker = certTracker

				                                                                                                                                                    
				localTxPool := txPool
				localKeyMgr := keyMgr
				localTxSigner := node.TxSigner
				localSenderMgr := senderManager
				localCertTracker := certTracker
				localDBMgr := dbManager
				localLiveness := livenessTracker
				localEventBus := consensusManager.GetEventBus()
				isObserver := cfg.ExplorerObserver || node.observerReplayFromGenesis
				node.startCertSigning = func() {
					certTracker.SetOnDigestReady(node.Address, func(cpHeight uint64, digest []byte, signerIndex uint32, isActive bool) {
						handleCertDigestReadyWithSigner(
							chainID,
							node.Address,
							cpHeight,
							digest,
							signerIndex,
							isActive,
							localCertTracker.GetPendingMinerByAddress,
							localKeyMgr,
							localTxSigner,
							func(tx *pb.AnyTx) error {
								if localTxPool == nil {
									return fmt.Errorf("txpool unavailable")
								}
								return localTxPool.SubmitTx(tx, "127.0.0.1", nil)
							},
							func(tx *pb.AnyTx) {
								if localSenderMgr != nil {
									localSenderMgr.BroadcastTx(tx)
								}
							},
						)
					})
					if !isObserver && localKeyMgr != nil && localKeyMgr.HasPrivateKey() && localEventBus != nil && localTxPool != nil && localDBMgr != nil {
						registrar := newBLS12381AutoRegistrarWithSigner(
							chainID,
							node.Address,
							localKeyMgr,
							localTxSigner,
							localDBMgr.GetAccount,
							func(addr string) bool { return localLiveness != nil && localLiveness.IsActiveOrProbation(addr) },
							func(tx *pb.AnyTx) error { return localTxPool.SubmitTx(tx, "127.0.0.1", nil) },
							func(tx *pb.AnyTx) {
								if localSenderMgr != nil {
									localSenderMgr.BroadcastTx(tx)
								}
							},
						)
						localEventBus.Subscribe(types.EventBlockFinalized, registrar.OnFinalizedEvent)
					}
				}
			}
		}
	}

	                                                                                                                           
	node.EventsHub = newEventsHub()
	node.EventsHub.marketRevision = txPool.MarketRevision
	node.EventsHub.attach(consensusManager.GetEventBus())

	                            
	handlerManager := handlers.NewHandlerManager(
		dbManager,
		consensusManager,
		node.Port,
		node.Address,
		senderManager,
		txPool,
		node.Logger,
		cfg,
	)
	node.HandlerManager = handlerManager
	if err := handlerManager.BindFrostGuardianNetwork(node.NetworkChainID); err != nil {
		return fmt.Errorf("bind guardian network: %w", err)
	}
	handlerManager.SetPeerGateLiveness(livenessTracker)
	handlerManager.SetMinerEndpointOverrides(endpointOverrides)
	handlerManager.SetKeyManager(keyMgr)
	handlerManager.SetEmergencyStop(node.Emergency)
	handlerManager.SetOperatorControlAPI(node.EnableOperatorControlAPI)
	handlerManager.SetBuildInfo(BuildVersion, BuildCommit)

	                                                                                        
	if !cfg.ExplorerObserver && !node.observerReplayFromGenesis && keyMgr != nil && keyMgr.HasPrivateKey() {
		watcher := newEndpointSelfHealWatcher(node.NetworkChainID, node, livenessTracker, cfg.Network.AutoUpdateMinerEndpoint)
		consensusManager.SetObservedRemoteIPHandler(watcher.ObservePeerReport)
		watcherCtx, watcherCancel := context.WithCancel(context.Background())
		prevCancel := node.Cancel
		node.Cancel = func() {
			watcherCancel()
			if prevCancel != nil {
				prevCancel()
			}
		}
		watcher.Start(watcherCtx)
	}

	                                                                                               
	if !cfg.ExplorerObserver && cfg.Oracle.Enabled {
		stopOracle, oracleErr := startNodeOracleReporter(node, cfg.Oracle, node.NetworkChainID, livenessTracker)
		if oracleErr != nil {
			return fmt.Errorf("initialize oracle reporter: %w", oracleErr)
		}
		node.OracleReporterStop = stopOracle
	}

	return nil
}

func nodeConsensusConfig(cfg *config.Config, replayHistory bool) *consensus.Config {
	runtime := consensus.NewRuntimeConfig(cfg.Consensus, cfg.Window)
	if cfg.ExplorerObserver && replayHistory {
		                                                                   
		                                                                   
		runtime.Sync.DeepLagStateSyncThreshold = math.MaxUint64
	}
	return runtime
}

                                                                             
                                                                           
func checkObserverAccount(read func(string) ([]byte, bool, error), address string) error {
	raw, found, err := read(keys.KeyAccount(address))
	if err != nil {
		return fmt.Errorf("check local observer account: %w", err)
	}
	if found {
		var account pb.Account
		if err := proto.Unmarshal(raw, &account); err != nil {
			return fmt.Errorf("decode local observer account: %w", err)
		}
		if account.IsMiner {
			return fmt.Errorf("--observer-replay-from-genesis cannot be used by a registered miner")
		}
	}
	return nil
}

                                                 
func startHTTPServerWithSignal(node *NodeInstance, readyChan chan<- int, errorChan chan<- error) error {
	                   
	mux := http.NewServeMux()

	                                                 
	restoreThreadLogger := logs.SetThreadLogger(node.Logger)
	defer restoreThreadLogger()

	                                            
	restoreNodeContext := logs.SetThreadNodeContext(node.Address)
	defer restoreNodeContext()

	                                   
	node.HandlerManager.RegisterRoutes(mux)

	registerSimulatorControlRoute(mux, node)

	                                                                                             
	if node.EventsHub != nil {
		mux.HandleFunc("/events/stream", node.EventsHub.handleWS)
	}

	                                                                             
	                                                                           
	handler := node.HandlerManager.WrapTraffic(mux, wrapHandlerWithLatencyMetrics(node, mux, mux))

	                                                                            
	                                                                             
	                                                                           
	tlsDir := filepath.Join(node.DataPath, "runtime", "tls")
	if err := os.MkdirAll(tlsDir, 0o700); err != nil {
		errorChan <- fmt.Errorf("Node %d: Failed to create TLS directory: %v", node.ID, err)
		return err
	}
	certFile := filepath.Join(tlsDir, "server.crt")
	keyFile := filepath.Join(tlsDir, "server.key")

	if err := generateSelfSignedCert(certFile, keyFile); err != nil {
		errorChan <- fmt.Errorf("Node %d: Failed to generate certificate: %v", node.ID, err)
		return err
	}

	                  
	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{},
		MinVersion:   tls.VersionTLS13,
		MaxVersion:   tls.VersionTLS13,
		                                              
		NextProtos: []string{"h3", "h3-29", "h3-28", "h3-27", "http/1.1"},                              
	}

	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		errorChan <- fmt.Errorf("Node %d: Failed to load certificate: %v", node.ID, err)
		return err
	}
	tlsConfig.Certificates = append(tlsConfig.Certificates, cert)

	serverCfg := node.ServerConfig
	if serverCfg.MaxConnections <= 0 {
		serverCfg = config.DefaultConfig().Server
	}
	connectionBudget := newConnectionGuard(serverCfg.MaxConnections, serverCfg.MaxConnectionsPerIP, node.HandlerManager.IsVerifiedPeerIP)

	                   
	quicConfig := &quic.Config{
		KeepAlivePeriod:                serverCfg.QUICKeepAlivePeriod,
		HandshakeIdleTimeout:           serverCfg.QUICHandshakeIdleTimeout,
		MaxIdleTimeout:                 serverCfg.QUICMaxIdleTimeout,
		InitialStreamReceiveWindow:     512 << 10,
		MaxStreamReceiveWindow:         2 << 20,
		InitialConnectionReceiveWindow: 1 << 20,
		MaxConnectionReceiveWindow:     8 << 20,
		MaxIncomingStreams:             serverCfg.QUICMaxIncomingStreams,
		MaxIncomingUniStreams:          serverCfg.QUICMaxIncomingUniStreams,
		Allow0RTT:                      false,
	}

	                        
	quicListenAddr := strings.TrimSpace(node.ListenAddr)
	if quicListenAddr == "" {
		quicListenAddr, err = resolveNodeListenAddr("", nodeAdvertiseAddr(node), node.Port)
		if err != nil {
			errorChan <- fmt.Errorf("Node %d: Invalid listen address: %v", node.ID, err)
			return err
		}
	}

	server := &http3.Server{
		Addr:           quicListenAddr,
		Handler:        handler,
		TLSConfig:      tlsConfig,
		QUICConfig:     quicConfig,
		MaxHeaderBytes: serverCfg.MaxHeaderBytes,
		IdleTimeout:    serverCfg.HTTPIdleTimeout,
	}
	node.HTTP3Server = server

	udpListenAddr, err := net.ResolveUDPAddr("udp4", quicListenAddr)
	if err != nil {
		errorChan <- fmt.Errorf("Node %d: Failed to resolve QUIC listener %s: %v", node.ID, quicListenAddr, err)
		return err
	}
	udpConn, err := net.ListenUDP("udp4", udpListenAddr)
	if err != nil {
		errorChan <- fmt.Errorf("Node %d: Failed to create QUIC UDP listener %s: %v", node.ID, quicListenAddr, err)
		return err
	}
	quicTransport := &quic.Transport{
		Conn:                udpConn,
		VerifySourceAddress: shouldVerifyQUICSource,
		ConnContext: func(ctx context.Context, info *quic.ClientInfo) (context.Context, error) {
			release, ok := connectionBudget.acquire(info.RemoteAddr)
			if !ok {
				return nil, errors.New("QUIC connection limit reached")
			}
			go func() {
				<-ctx.Done()
				release()
			}()
			return ctx, nil
		},
	}
	listener, err := quicTransport.ListenEarly(tlsConfig, quicConfig)
	if err != nil {
		_ = quicTransport.Close()
		errorChan <- fmt.Errorf("Node %d: Failed to create QUIC listener: %v", node.ID, err)
		return err
	}
	defer quicTransport.Close()

	                                                                          
	                                                                             
	                              
	tcpServer := &http.Server{
		Addr:              quicListenAddr,
		Handler:           handler,
		TLSConfig:         tlsConfig,
		ReadHeaderTimeout: serverCfg.HTTPReadHeaderTimeout,
		ReadTimeout:       serverCfg.HTTPTimeout,
		WriteTimeout:      serverCfg.HTTPTimeout,
		IdleTimeout:       serverCfg.HTTPIdleTimeout,
		MaxHeaderBytes:    serverCfg.MaxHeaderBytes,
	}
	node.Server = tcpServer
	tcpListener, err := net.Listen("tcp", tcpServer.Addr)
	if err != nil {
		_ = listener.Close()
		err = fmt.Errorf("Node %d: Failed to create TCP TLS listener %s: %w", node.ID, tcpServer.Addr, err)
		errorChan <- err
		return err
	}
	defer tcpListener.Close()
	defer tcpServer.Close()

	localRPC, err := startLocalMinerRPC(node)
	if err != nil {
		errorChan <- err
		return err
	}
	node.LocalMinerRPC = localRPC
	defer localRPC.Close()

	logs.Info("Node %d: Starting HTTP/3 and TCP TLS servers on %s", node.ID, quicListenAddr)

	                                                                            
	                                                                          
	readyChan <- node.ID

	go func() {
		limitedListener := &guardedListener{Listener: tcpListener, guard: connectionBudget}
		if err := tcpServer.ServeTLS(limitedListener, "", ""); err != nil && err != http.ErrServerClosed {
			logs.Error("Node %d: TCP TLS Server error: %v", node.ID, err)
		}
	}()

	                                                                                    
	pprofPort := 0
	if p, err := strconv.Atoi(node.Port); err == nil {
		pprofPort = p + 1000                       
	}
	if node.EnablePprof && pprofPort > 0 {
		pprofMux := http.NewServeMux()
		pprofMux.HandleFunc("/debug/pprof/", pprof.Index)
		pprofMux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
		pprofMux.HandleFunc("/debug/pprof/profile", pprof.Profile)
		pprofMux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
		pprofMux.HandleFunc("/debug/pprof/trace", pprof.Trace)
		pprofMux.HandleFunc("/debug/pprof/heap", pprof.Handler("heap").ServeHTTP)

		bindHost := strings.TrimSpace(node.PprofBind)
		if bindHost == "" {
			bindHost = "127.0.0.1"
		}
		pprofAddr := net.JoinHostPort(bindHost, strconv.Itoa(pprofPort))
		pprofServer := &http.Server{
			Addr:              pprofAddr,
			Handler:           wrapPprofHandler(pprofMux, 1),
			ReadHeaderTimeout: serverCfg.HTTPReadHeaderTimeout,
			IdleTimeout:       serverCfg.HTTPIdleTimeout,
			MaxHeaderBytes:    serverCfg.MaxHeaderBytes,
		}
		pprofListener, err := net.Listen("tcp", pprofAddr)
		if err != nil {
			logs.Error("Node %d: pprof HTTP listen error: %v", node.ID, err)
		} else {
			node.PProfServer = pprofServer
			defer pprofListener.Close()
			defer pprofServer.Close()
			pprofConnections := newConnectionGuard(2, 2, nil)
			go func() {
				logs.Info("Node %d: Starting pprof HTTP server on %s", node.ID, pprofAddr)
				limitedListener := &guardedListener{Listener: pprofListener, guard: pprofConnections}
				if err := pprofServer.Serve(limitedListener); err != nil && err != http.ErrServerClosed {
					logs.Error("Node %d: pprof HTTP Server error: %v", node.ID, err)
				}
			}()
		}
	}

	                                          
	if err := server.ServeListener(listener); err != nil {
		if isServerClosedErr(err) {
			return nil
		}
		logs.Error("Node %d: HTTP/3 Server error: %v", node.ID, err)
		return err
	}

	return nil
}

                                                                             
                                                     
func registerSimulatorControlRoute(mux *http.ServeMux, node *NodeInstance) {
	if mux == nil || node == nil || !node.EnableOperatorControlAPI {
		return
	}
	mux.HandleFunc("/simulator/config", requireExplorerServiceToken(func(w http.ResponseWriter, r *http.Request) {
		if globalSimulator == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprintf(w, `{"error":"simulator not running"}`)
			return
		}
		globalSimulator.HandleSimulatorConfig(w, r)
	}))
}

                     
func shutdownAllNodes(nodes []*NodeInstance) {
	for _, node := range nodes {
		if node == nil {
			continue
		}
		node.Logger.Info("Stopping node %d...", node.ID)
		if node.Emergency != nil {
			node.Emergency.Stop("node shutdown")
		}

		                                                         
		if node.OracleReporterStop != nil {
			node.OracleReporterStop()
			node.OracleReporterStop = nil
		}
		if node.Cancel != nil {
			node.Cancel()
			node.Cancel = nil
		}
		if node.FrostRuntime != nil {
			node.FrostRuntime.Stop()
		}

		                        
		if node.ConsensusManager != nil {
			node.ConsensusManager.Stop()
		}

		                   
		if node.TxPool != nil {
			node.TxPool.Stop()
		}

		                                            
		if node.EventsHub != nil {
			node.EventsHub.closeAll()
		}

		                           
		if node.HTTP3Server != nil {
			if err := node.HTTP3Server.Close(); err != nil && !isServerClosedErr(err) {
				node.Logger.Warn("Node %d: failed to close HTTP/3 server: %v", node.ID, err)
			}
		}
		if node.Server != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if err := node.Server.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
				node.Logger.Warn("Node %d: failed to shutdown TCP server: %v", node.ID, err)
			}
			cancel()
		}
		if node.PProfServer != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			if err := node.PProfServer.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
				node.Logger.Warn("Node %d: failed to shutdown pprof server: %v", node.ID, err)
			}
			cancel()
		}
		if node.HandlerManager != nil {
			node.HandlerManager.StopPeerGate()
		}

		                           
		if node.SenderManager != nil {
			node.SenderManager.Stop()
		}

		                           
		if node.DBManager != nil {
			node.DBManager.Close()
		}

		node.Logger.Info("Node %d stopped.", node.ID)
	}
}

func isServerClosedErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, http.ErrServerClosed) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "server closed") ||
		strings.Contains(msg, "closed network connection") ||
		strings.Contains(msg, "use of closed network connection")
}

                                                                                                                
                                                                        
func postBootstrapInitCertChain(
	node *NodeInstance,
	cfg *config.Config,
	mode BootstrapMode,
	shouldBootstrap bool,
	genesisPeers []PeerInfo,
	genesisCfg *config.GenesisConfig,
) error {
	if node == nil || node.ConsensusManager == nil || node.ConsensusManager.Node == nil {
		return fmt.Errorf("consensus node unavailable")
	}
	rs, ok := node.ConsensusManager.Node.GetBlockStore().(*consensus.RealBlockStore)
	if !ok {
		return fmt.Errorf("real block store unavailable")
	}
	exec := rs.GetExecutor()
	if exec == nil || exec.LivenessTracker == nil {
		return fmt.Errorf("VM liveness tracker unavailable")
	}
	lt, ok := exec.LivenessTracker.(*liveness.Tracker)
	if !ok || lt == nil {
		return fmt.Errorf("unsupported liveness tracker %T", exec.LivenessTracker)
	}
	dbm := node.DBManager
	                                                                           
	                                                                                   
	                                                                                     
	_, voterCount := lt.GetConsensusVoterSnapshot()
	if voterCount == 0 && shouldBootstrap {
		if err := bootstrapMinersToTracker(lt, dbm); err != nil {
			return err
		}
	} else if voterCount == 0 {
		return fmt.Errorf("persisted liveness registry is missing from resumed state")
	}
	                                                                         
	                                                                           
	                                                                            
	                                                                   
	if count, err := dbm.ReconcileMinerIndexFromLiveness(lt); err != nil {
		return fmt.Errorf("reconcile miner index from persisted liveness: %w", err)
	} else {
		logs.Info("[Liveness] Reconciled %d runtime miner index mappings", count)
	}
	                                      
	if exec.CertChainTracker != nil {
		certTracker, ok := exec.CertChainTracker.(*certchain.Tracker)
		if !ok || certTracker == nil {
			return fmt.Errorf("unsupported cert tracker %T", exec.CertChainTracker)
		}
		if err := bootstrapCertMinerSet(certTracker, lt, dbm, mode, shouldBootstrap, genesisPeers, genesisCfg); err != nil {
			return err
		}
	}
	return nil
}

                                                                                                   
func bootstrapMinersToTracker(tracker *liveness.Tracker, dbm *db.Manager) error {
	if tracker == nil || dbm == nil {
		return fmt.Errorf("liveness bootstrap dependencies are unavailable")
	}
	accts, err := dbm.Scan(keys.KeyAccount(""))
	if err != nil {
		return fmt.Errorf("scan genesis accounts: %w", err)
	}
	type minerSeed struct {
		Address string
		Index   uint64
	}
	miners := make([]minerSeed, 0, len(accts))
	for _, data := range accts {
		var acct pb.Account
		if err := proto.Unmarshal(data, &acct); err != nil {
			return fmt.Errorf("decode genesis account: %w", err)
		}
		if !acct.IsMiner || acct.Address == "" {
			continue
		}
		miners = append(miners, minerSeed{Address: acct.Address, Index: acct.Index})
	}
	sort.Slice(miners, func(i, j int) bool {
		if miners[i].Index != miners[j].Index {
			return miners[i].Index < miners[j].Index
		}
		return miners[i].Address < miners[j].Address
	})

	wv := &liveness.DirectWriter{
		SetFn: func(k string, v []byte) { dbm.EnqueueSet(k, string(v)) },
		DelFn: func(k string) { dbm.EnqueueDel(k) },
	}
	count := 0
	for _, m := range miners {
		balData, err := dbm.Get(keys.KeyBalance(m.Address, assetid.FB))
		if err != nil || len(balData) == 0 {
			return fmt.Errorf("genesis miner %s has no FB balance: %w", m.Address, err)
		}
		var rec pb.TokenBalanceRecord
		if err := proto.Unmarshal(balData, &rec); err != nil || rec.Balance == nil {
			return fmt.Errorf("genesis miner %s has an invalid FB balance", m.Address)
		}
		stake, err := strconv.ParseUint(rec.Balance.MinerLockedBalance, 10, 64)
		if err != nil {
			return fmt.Errorf("genesis miner %s has invalid miner_locked_balance: %w", m.Address, err)
		}
		if stake < vm.MinMinerStake.Uint64() {
			return fmt.Errorf("genesis miner %s stake %d is below minimum %s", m.Address, stake, vm.MinMinerStake)
		}
		idx, err := tracker.RegisterMinerAtHeight(wv, m.Address, stake, 0)                      
		if err != nil {
			return fmt.Errorf("register genesis miner %s: %w", m.Address, err)
		}
		if uint64(idx) != m.Index {
			return fmt.Errorf("genesis miner %s slot mismatch: account=%d liveness=%d", m.Address, m.Index, idx)
		}
		count++
	}
	if count == 0 {
		return fmt.Errorf("no genesis miners found")
	}
	logs.Info("[Liveness] Bootstrapped %d genesis miners as Active", count)
	return nil
}

                                                                         
                                                                             
                                                                            
                                                                      
func bootstrapCertMinerSet(
	certTracker *certchain.Tracker,
	lt *liveness.Tracker,
	dbm *db.Manager,
	mode BootstrapMode,
	shouldBootstrap bool,
	genesisPeers []PeerInfo,
	genesisCfg *config.GenesisConfig,
) error {
	if certTracker == nil || lt == nil || dbm == nil {
		return fmt.Errorf("certificate bootstrap dependencies are unavailable")
	}
	if len(certTracker.GetGenesisMinerSet()) > 0 {
		if len(certTracker.GetPrevMinerPubKeys()) == 0 {
			return fmt.Errorf("persisted certificate trust anchor has no current signer set")
		}
		return nil
	}
	if !shouldBootstrap {
		return fmt.Errorf("persisted genesis certificate validator set is missing")
	}

	if mode == LateJoin {
		snapshots, err := buildTrustedGenesisCertMinerSet(genesisPeers, genesisCfg)
		if err != nil {
			return fmt.Errorf("derive locally trusted genesis certificate validator set: %w", err)
		}
		if err := certTracker.UpdateMinerSet(snapshots); err != nil {
			return fmt.Errorf("install locally trusted genesis certificate anchor: %w", err)
		}
		logs.Info("[CertChain] Installed locally trusted genesis Active set with %d miners", len(snapshots))
		return nil
	}

	chainID := pb.GetDefaultChainID()
	if genesisCfg != nil && genesisCfg.EffectiveChainID() != 0 {
		chainID = genesisCfg.EffectiveChainID()
	}
	genesisAlgo := protocol.CertGenesisSignAlgo(chainID)
	active, err := vm.BuildCertificateActiveMinersForAlgo(lt, vm.NewStateView(dbm.Get, dbm.Scan), genesisAlgo)
	if err != nil {
		return fmt.Errorf("derive certificate bootstrap Active set: %w", err)
	}
	snapshots := make([]certchain.MinerSnapshot, len(active))
	for i, miner := range active {
		snapshots[i] = certchain.MinerSnapshot{
			Index:           miner.Index,
			Address:         miner.Address,
			PubKey:          append([]byte(nil), miner.PublicKey...),
			EffectiveWeight: miner.EffectiveWeight,
		}
	}
	if err := certTracker.UpdateMinerSet(snapshots); err != nil {
		return fmt.Errorf("install certificate bootstrap trust anchor: %w", err)
	}
	logs.Info("[CertChain] Bootstrapped complete strict Active set with %d miners", len(snapshots))
	return nil
}

                                                                             
                                                                    
                                                                              
                                                           
func buildTrustedGenesisCertMinerSet(peers []PeerInfo, genesisCfg *config.GenesisConfig) ([]certchain.MinerSnapshot, error) {
	if genesisCfg == nil {
		return nil, fmt.Errorf("genesis config is unavailable")
	}
	if len(peers) == 0 {
		return nil, fmt.Errorf("peers.json must contain the complete genesis validator manifest")
	}

	genesisAlgo := protocol.CertGenesisSignAlgo(genesisCfg.EffectiveChainID())
	snapshots := make([]certchain.MinerSnapshot, 0, len(peers))
	for _, configured := range peers {
		if !configured.IsMiner {
			continue
		}
		peer, err := normalizePeerIdentity(configured)
		if err != nil {
			return nil, err
		}
		if peer.Index < 0 || uint64(peer.Index) > uint64(^uint32(0)) {
			return nil, fmt.Errorf("genesis miner index %d is outside uint32 range", peer.Index)
		}
		var certPubKey []byte
		if genesisAlgo == pb.SignAlgo_SIGN_ALGO_BLS12381_G2 {
			certPubKey = peer.BLS12381PublicKey
		} else {
			certPubKey = peer.BLSPublicKey
		}
		if peer.Address == "" || len(certPubKey) == 0 {
			return nil, fmt.Errorf("genesis miner %d requires canonical address and %s public key", peer.Index, genesisAlgo.String())
		}

		stake, err := genesisMinerStake(genesisCfg, peer.Address)
		if err != nil {
			return nil, fmt.Errorf("genesis miner %d (%s): %w", peer.Index, peer.Address, err)
		}
		weight := protocol.ConsensusWeight(stake.Uint64())

		snapshots = append(snapshots, certchain.MinerSnapshot{
			Index:           uint32(peer.Index),
			Address:         peer.Address,
			PubKey:          append([]byte(nil), certPubKey...),
			EffectiveWeight: weight,
		})
	}
	if len(snapshots) == 0 {
		return nil, fmt.Errorf("peers.json contains no genesis miners")
	}
	sort.Slice(snapshots, func(i, j int) bool {
		if snapshots[i].Index != snapshots[j].Index {
			return snapshots[i].Index < snapshots[j].Index
		}
		return snapshots[i].Address < snapshots[j].Address
	})
	return snapshots, nil
}
