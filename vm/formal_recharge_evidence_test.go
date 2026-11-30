package vm

import (
	"dex/assetid"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/witness"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

                                                                    
  
                                                                            
                                                                              
                                                                             
                                                                                   
                                                                                

var formalEvidenceChains = []string{"btc", "eth", "bnb", "base", "arb", "trx", "doge"}

const (
	formalEvidenceProdChainID        uint64 = 51025
	formalEvidenceProdActivateHeight uint64 = 6000
	formalEvidenceLocalActivate      uint64 = 1
)

func formalEvidenceActive(chainID, height uint64) bool {
	switch chainID {
	case protocol.Local20ChainID:
		return height >= formalEvidenceLocalActivate
	case formalEvidenceProdChainID:
		return height >= formalEvidenceProdActivateHeight
	default:
		return false
	}
}

func formalEvidenceKAt(chainID, height uint64, chain string) uint64 {
	switch chain {
	case "btc":
		return 2
	case "eth", "bnb", "arb":
		if formalEvidenceActive(chainID, height) {
			return 1
		}
		return 64
	case "base":
		return 64
	case "trx":
		return 20
	default:
		return 0
	}
}

func formalEvidenceIsEVM(chain string) bool {
	return chain == "eth" || chain == "bnb" || chain == "base" || chain == "arb"
}

                                                                                    
func formalEvidenceHashOK(chain, hash string) bool {
	body := hash
	switch {
	case formalEvidenceIsEVM(chain):
		if len(hash) != 66 || hash[0] != '0' || hash[1] != 'x' {
			return false
		}
		body = hash[2:]
	case chain == "btc" || chain == "trx":
		if len(hash) != 64 {
			return false
		}
	default:
		return false
	}
	for i := 0; i < len(body); i++ {
		c := body[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

                                                                               
                                                          
func formalEvidenceAdmitAt(chainID, height uint64, chain string, arbitration bool, v *pb.WitnessVote) bool {
	if arbitration || v.GetVoteType() != pb.WitnessVoteType_VOTE_PASS {
		return true
	}
	k := formalEvidenceKAt(chainID, height, chain)
	if k == 0 || v.RechargeBlockHeight == 0 || v.RechargeBlockHash == "" || v.ReferenceBlockHash == "" {
		return false
	}
	recharge := new(big.Int).SetUint64(v.RechargeBlockHeight)
	reference := new(big.Int).SetUint64(v.ReferenceBlockHeight)
	if reference.Cmp(recharge) < 0 {
		return false
	}
	depth := new(big.Int).Sub(reference, recharge)
	depth.Add(depth, big.NewInt(1))
	if depth.Cmp(new(big.Int).SetUint64(k)) < 0 {
		return false
	}
	return formalEvidenceHashOK(chain, v.RechargeBlockHash) && formalEvidenceHashOK(chain, v.ReferenceBlockHash)
}

                                                                                
                                             
func formalEvidenceHash(chain string, class int64, seed byte) string {
	body := strings.Repeat(fmt.Sprintf("%02x", seed), 32)
	canonical := body
	if formalEvidenceIsEVM(chain) {
		canonical = "0x" + body
	}
	switch class {
	case 0:
		return canonical
	case 1:
		return ""
	case 2:
		if formalEvidenceIsEVM(chain) {
			return "0x" + strings.ToUpper(body)
		}
		return strings.ToUpper(body)
	case 3:
		return canonical[:len(canonical)-1]
	case 4:
		if formalEvidenceIsEVM(chain) {
			return body
		}
		return "0x" + body
	case 5:
		return canonical[:len(canonical)-1] + "g"
	}
	panic(fmt.Sprintf("unknown hash class %d", class))
}

func formalEvidenceVoteType(choice int64) pb.WitnessVoteType {
	switch choice {
	case 0:
		return pb.WitnessVoteType_VOTE_PASS
	case 1:
		return pb.WitnessVoteType_VOTE_FAIL
	case 2:
		return pb.WitnessVoteType_VOTE_ABSTAIN
	}
	panic(fmt.Sprintf("unknown choice %d", choice))
}

func formalEvidenceWalletChoice(t pb.WitnessVoteType) string {
	return strings.TrimPrefix(t.String(), "VOTE_")
}

type formalEvidenceNode struct {
	t        *testing.T
	manager  *db.Manager
	executor *Executor
	service  *witness.Service
	chainID  uint64
	parent   string
	height   uint64
	label    string
}

func newFormalEvidenceNodeOnChain(t *testing.T, chainID, startHeight uint64, fixture StateView, label string, prepare func(*witness.Service)) *formalEvidenceNode {
	t.Helper()
	if startHeight > 0 {
		require.NoError(t, (&Executor{networkChainID: chainID}).applyProtocolMigrations(fixture, 1))
	}
	manager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("formal-evidence-"+label, 0))
	require.NoError(t, err)
	t.Cleanup(manager.Close)
	manager.InitWriteQueue(256, 20*time.Millisecond)
	_, err = manager.SyncStateUpdates(0, writeOpsAsInterfaces(fixture.Diff()))
	require.NoError(t, err)
	registry := NewHandlerRegistry()
	require.NoError(t, RegisterDefaultHandlers(registry))
	executor := NewExecutor(manager, registry, nil)
	executor.SetNetworkChainID(chainID)
	service := witness.NewService(witness.DefaultConfig())
	t.Cleanup(service.Stop)
	executor.SetWitnessService(service)
	if prepare != nil {
		prepare(service)
	}
	return &formalEvidenceNode{t: t, manager: manager, executor: executor, service: service,
		chainID: chainID, parent: "formal-evidence-genesis", height: startHeight, label: label}
}

func newFormalEvidenceNode(t *testing.T, fixture StateView, label string, prepare func(*witness.Service)) *formalEvidenceNode {
	return newFormalEvidenceNodeOnChain(t, formalWalletActionChain, 0, fixture, label, prepare)
}

func (n *formalEvidenceNode) commit(txs ...*pb.AnyTx) (map[string]*Receipt, error) {
	n.t.Helper()
	n.height++
	blockID := fmt.Sprintf("formal-evidence-%d", n.height)
	body := make([]*pb.AnyTx, 0, len(txs))
	for _, tx := range txs {
		body = append(body, proto.Clone(tx).(*pb.AnyTx))
	}
	block := &pb.Block{
		BlockHash: blockID,
		Header: &pb.BlockHeader{
			PrevBlockHash: n.parent, Height: n.height, Timestamp: int64(n.height),
			StateRoot: n.manager.GetStateFingerprint(),
		},
		Body: body,
	}
	if err := n.executor.CommitFinalizedBlock(block); err != nil {
		return nil, err
	}
	n.parent = blockID
	receipts := n.executor.TakeCommittedReceipts(blockID)
	                                                                         
	require.NoError(n.t, n.manager.ForceFlush())
	return receipts, nil
}

func (n *formalEvidenceNode) raw(key string) []byte {
	n.t.Helper()
	                                                               
	values, err := n.manager.GetKVs([]string{key})
	require.NoError(n.t, err)
	return values[key]
}

func (n *formalEvidenceNode) decode(key string, target proto.Message) bool {
	n.t.Helper()
	value := n.raw(key)
	if len(value) == 0 {
		return false
	}
	require.NoError(n.t, proto.Unmarshal(value, target), key)
	return true
}

func (n *formalEvidenceNode) fb(address string) *big.Int {
	n.t.Helper()
	record := &pb.TokenBalanceRecord{}
	if !n.decode(keys.KeyBalance(address, assetid.FB), record) {
		return new(big.Int)
	}
	value, ok := new(big.Int).SetString(record.GetBalance().GetBalance(), 10)
	require.True(n.t, ok)
	return value
}

func formalEvidenceNativeVoteOnChain(chainID uint64, requestID, voter string, v *pb.WitnessVote, reason string) *pb.AnyTx {
	vote := proto.Clone(v).(*pb.WitnessVote)
	vote.RequestId, vote.WitnessAddress, vote.Reason = requestID, voter, reason
	tx := &pb.AnyTx{Content: &pb.AnyTx_WitnessVoteTx{WitnessVoteTx: &pb.WitnessVoteTx{
		Base: &pb.BaseMessage{FromAddress: voter, Fee: "1000", ChainId: chainID},
		Vote: vote,
	}}}
	tx.GetBase().TxId = tx.GenerateTxID()
	return tx
}

func formalEvidenceNativeVote(requestID, voter string, v *pb.WitnessVote, reason string) *pb.AnyTx {
	return formalEvidenceNativeVoteOnChain(formalWalletActionChain, requestID, voter, v, reason)
}

func formalEvidenceArbitrationVoteOnChain(chainID uint64, challengeID, requestID, voter string, v *pb.WitnessVote, reason string) *pb.AnyTx {
	vote := proto.Clone(v).(*pb.WitnessVote)
	vote.RequestId, vote.WitnessAddress, vote.Reason, vote.BallotRound, vote.Round = requestID, voter, reason, 2, 0
	tx := &pb.AnyTx{Content: &pb.AnyTx_ArbitrationVoteTx{ArbitrationVoteTx: &pb.ArbitrationVoteTx{
		Base:        &pb.BaseMessage{FromAddress: voter, Fee: "1000", ChainId: chainID},
		ChallengeId: challengeID, BallotRound: 2, Vote: vote,
	}}}
	tx.GetBase().TxId = tx.GenerateTxID()
	return tx
}

                                                                           
func formalEvidenceWalletAdmit(v *pb.WitnessVote) bool {
	if v.GetVoteType() != pb.WitnessVoteType_VOTE_PASS {
		return v.RechargeBlockHeight == 0 && v.RechargeBlockHash == "" &&
			v.ReferenceBlockHeight == 0 && v.ReferenceBlockHash == ""
	}
	if v.RechargeBlockHeight == 0 || v.ReferenceBlockHeight < v.RechargeBlockHeight {
		return false
	}
	evmOK := formalEvidenceHashOK("eth", v.RechargeBlockHash) && formalEvidenceHashOK("eth", v.ReferenceBlockHash)
	btcOK := formalEvidenceHashOK("btc", v.RechargeBlockHash) && formalEvidenceHashOK("btc", v.ReferenceBlockHash)
	return evmOK || btcOK
}

                                                                           
                                                                               
                                                                           
                                                                                
func formalEvidenceWalletVoteOnChain(t *testing.T, chainID uint64, secret byte, requestID string, v *pb.WitnessVote, reason string, until, execHeight uint64, expectOK bool) *pb.AnyTx {
	t.Helper()
	account := formalWalletActionAddress(t, secret)
	intent := txverify.Local20WalletActionIntent{
		Account: account, Action: "witness_vote", Nonce: "0", ValidUntilHeight: strconv.FormatUint(until, 10),
		Fields: map[string]string{
			"requestId": requestID, "round": "1", "vote": formalEvidenceWalletChoice(v.VoteType), "reason": reason,
			"rechargeBlockHeight":  strconv.FormatUint(v.RechargeBlockHeight, 10),
			"rechargeBlockHash":    v.RechargeBlockHash,
			"referenceBlockHeight": strconv.FormatUint(v.ReferenceBlockHeight, 10),
			"referenceBlockHash":   v.ReferenceBlockHash,
		},
	}
	digest := formalWalletActionDigest(t, intent, chainID, formalWalletExpectedDomainName(chainID), "0.00001000")
	sig := formalWalletActionSign(t, digest, secret, false)
	prodDigest, digestErr := txverify.WalletActionDigestForChain(chainID, intent)
	tx, buildErr := txverify.BuildWalletActionForChain(chainID, intent, sig)
	if !expectOK {
		require.Error(t, digestErr, "stateless Digest must reject invalid wallet witness evidence")
		require.Error(t, buildErr, "stateless Build must reject invalid wallet witness evidence")
		rawTx := formalWalletWitnessVoteRawTxForChain(t, chainID, intent, sig)
		require.Error(t, txverify.Verify(rawTx, chainID), "stateless Verify must reject invalid wallet witness evidence")
		require.Error(t, txverify.VerifyAtHeight(rawTx, chainID, execHeight), "VerifyAtHeight must reject invalid wallet witness evidence")
		return nil
	}
	require.NoError(t, digestErr)
	require.Equal(t, digest, prodDigest)
	require.NoError(t, buildErr)
	require.NoError(t, txverify.Verify(tx, chainID))
	require.NoError(t, txverify.VerifyAtHeight(tx, chainID, execHeight))
	return tx
}

func formalEvidenceSameEvidence(t *testing.T, want, got *pb.WitnessVote) {
	t.Helper()
	require.Equal(t, want.RechargeBlockHeight, got.RechargeBlockHeight)
	require.Equal(t, want.RechargeBlockHash, got.RechargeBlockHash)
	require.Equal(t, want.ReferenceBlockHeight, got.ReferenceBlockHeight)
	require.Equal(t, want.ReferenceBlockHash, got.ReferenceBlockHash)
}

                                                                              
             
                                                                              

type formalEvidenceInt struct {
	Value string `json:"#bigint"`
}

func (i formalEvidenceInt) int(t *testing.T) int64 {
	t.Helper()
	v, err := strconv.ParseInt(i.Value, 10, 64)
	require.NoError(t, err, "ITF integer %q", i.Value)
	return v
}

type formalEvidenceModelVote struct {
	Voter, Stage, Choice           formalEvidenceInt
	Wallet                         bool
	RechargeHeight, RechargeHash   formalEvidenceInt
	ReferenceHeight, ReferenceHash formalEvidenceInt
}

type formalEvidenceModelStored struct {
	Present                        bool
	Choice                         formalEvidenceInt
	RechargeHeight, RechargeHash   formalEvidenceInt
	ReferenceHeight, ReferenceHash formalEvidenceInt
}

type formalEvidenceModelState struct {
	CaseNo, Chain formalEvidenceInt
	Active        bool
	RechargeReal  bool
	Stored        struct {
		Map [][2]json.RawMessage `json:"#map"`
	}
	Slashed struct {
		Set []formalEvidenceInt `json:"#set"`
	}
	FinalVerdict formalEvidenceInt
	Credited     bool
	ChargedFees  formalEvidenceInt
	Last         struct {
		Edge, Kind                                      formalEvidenceInt
		PrevActive                                      bool
		Input                                           formalEvidenceModelVote
		Truth, WalletOK, EvidenceOK, Accepted, Refunded bool
		BusinessWrite, WasPresent, AcceptedOtherView    bool
		Verdict                                         formalEvidenceInt
		Honest                                          bool
	}
}

func (s formalEvidenceModelState) stored(t *testing.T) map[int64]formalEvidenceModelStored {
	t.Helper()
	out := make(map[int64]formalEvidenceModelStored, len(s.Stored.Map))
	for _, pair := range s.Stored.Map {
		var key formalEvidenceInt
		var value formalEvidenceModelStored
		require.NoError(t, json.Unmarshal(pair[0], &key))
		require.NoError(t, json.Unmarshal(pair[1], &value))
		out[key.int(t)] = value
	}
	require.Len(t, out, 5)
	return out
}

func formalEvidenceVoterSecret(voter int64) byte { return byte(0x60 + voter) }

func formalEvidenceRechargeSeed(voter int64) byte  { return byte(0xa0 + voter) }
func formalEvidenceReferenceSeed(voter int64) byte { return byte(0xc0 + voter) }

func formalEvidenceModelToVote(t *testing.T, chain string, in formalEvidenceModelVote) *pb.WitnessVote {
	t.Helper()
	voter := in.Voter.int(t)
	vote := &pb.WitnessVote{VoteType: formalEvidenceVoteType(in.Choice.int(t)), Round: 1}
	if h := in.RechargeHeight.int(t); h >= 0 {
		vote.RechargeBlockHeight = uint64(h)
	}
	if h := in.ReferenceHeight.int(t); h >= 0 {
		vote.ReferenceBlockHeight = uint64(h)
	}
	vote.RechargeBlockHash = formalEvidenceHash(chain, in.RechargeHash.int(t), formalEvidenceRechargeSeed(voter))
	vote.ReferenceBlockHash = formalEvidenceHash(chain, in.ReferenceHash.int(t), formalEvidenceReferenceSeed(voter))
	return vote
}

func formalEvidenceSeedITF(t *testing.T, cases map[int64]string, voters map[int64]string, createHeight, deadlineHeight uint64) StateView {
	t.Helper()
	fixture := newMemStateView()
	formalMetadataSeedGenesis(t, fixture, strconv.FormatInt(int64(len(voters))*2000000000, 10))
	ids := make([]int64, 0, len(voters))
	for id := range voters {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	selected := make([]string, 0, len(ids))
	for _, id := range ids {
		address := voters[id]
		selected = append(selected, address)
		fixture.Set(keys.KeyAccount(address), mustMarshalProto(t, &pb.Account{Address: address, Nonce: 7}))
		                                                                                 
		SetBalance(fixture, address, assetid.FB, &pb.TokenBalance{Balance: "2000000000"})
	}
	for caseNo, chain := range cases {
		request := &pb.RechargeRequest{
			RequestId: fmt.Sprintf("fe-case-%d", caseNo), NativeChain: chain,
			Status: pb.RechargeRequestStatus_RECHARGE_VOTING, Round: 1,
			CreateHeight: createHeight, DeadlineHeight: deadlineHeight,
			SelectedWitnesses: selected, ArbitrationProtocolVersion: protocol.ArbitrationProtocolVersion,
		}
		fixture.Set(keys.KeyRechargeRequest(request.RequestId), mustMarshalProto(t, request))
		arbitration := &pb.RechargeRequest{
			RequestId: fmt.Sprintf("fe-arb-%d", caseNo), NativeChain: chain,
			Status: pb.RechargeRequestStatus_RECHARGE_CHALLENGED, Round: 1,
			CreateHeight: createHeight, DeadlineHeight: deadlineHeight,
			SelectedWitnesses: selected, ArbitrationProtocolVersion: protocol.ArbitrationProtocolVersion,
		}
		fixture.Set(keys.KeyRechargeRequest(arbitration.RequestId), mustMarshalProto(t, arbitration))
		challenge := &pb.ChallengeRecord{
			ChallengeId: fmt.Sprintf("fe-arb-ch-%d", caseNo), RequestId: arbitration.RequestId,
			Status: pb.ChallengeStatus_CHALLENGE_ACTIVE, DeadlineHeight: deadlineHeight, Arbitrators: selected[1:],
			ArbitrationRound: 1, BallotRound: 2, OrdinaryThresholdBps: 7500, OrdinaryCommitteeSizes: []uint32{4, 8, 16},
		}
		fixture.Set(keys.KeyChallengeRecord(challenge.ChallengeId), mustMarshalProto(t, challenge))
	}
	return fixture
}

func TestFormalRechargeEvidenceITF(t *testing.T) {
	pattern := os.Getenv("DEX_FORMAL_ITF_RECHARGE_EVIDENCE")
	if pattern == "" {
		t.Skip("formal/formal_recharge_evidence.ps1 supplies the model ITF")
	}
	paths, err := filepath.Glob(pattern)
	require.NoError(t, err)
	require.Len(t, paths, 1)
	                                                                            
	                                                                   
	data, err := os.ReadFile(paths[0])
	require.NoError(t, err)
	var trace struct {
		States []json.RawMessage `json:"states"`
	}
	require.NoError(t, json.Unmarshal(data, &trace))
	require.Len(t, trace.States, 77)
	states := make([]formalEvidenceModelState, len(trace.States))
	cases := map[int64]string{}
	preBlocks := uint64(0)
	for i, raw := range trace.States {
		require.NoError(t, json.Unmarshal(raw, &states[i]))
		chain := states[i].Chain.int(t)
		require.True(t, chain >= 0 && int(chain) < len(formalEvidenceChains))
		cases[states[i].CaseNo.int(t)] = formalEvidenceChains[chain]
		if i > 0 && !states[i].Active && states[i].Last.Kind.int(t) == 1 && (!states[i].Last.Input.Wallet || states[i].Last.WalletOK) {
			preBlocks++
		}
	}
	voters := map[int64]string{}
	for id := int64(1); id <= 5; id++ {
		voters[id] = formalWalletActionAddress(t, formalEvidenceVoterSecret(id))
	}
	voterIndex := map[string]int64{}
	for id, address := range voters {
		voterIndex[address] = id
	}
	                                                                               
	                                                                             
	                                                              
	require.Less(t, preBlocks, formalEvidenceProdActivateHeight-1)
	startHeight := formalEvidenceProdActivateHeight - 1 - preBlocks
	node := newFormalEvidenceNodeOnChain(t, formalEvidenceProdChainID, startHeight,
		formalEvidenceSeedITF(t, cases, voters, formalEvidenceProdActivateHeight-100, formalEvidenceProdActivateHeight+5000), "itf", nil)
	poolBefore := node.fb(RuntimeFeePoolAccount)

	for i := 1; i < len(states); i++ {
		model := states[i]
		require.EqualValues(t, i, model.Last.Edge.int(t))
		caseNo := model.CaseNo.int(t)
		chain := cases[caseNo]
		requestID := fmt.Sprintf("fe-case-%d", caseNo)
		t.Run(fmt.Sprintf("edge-%d", i), func(t *testing.T) {
			switch model.Last.Kind.int(t) {
			case 1:
				in := model.Last.Input
				voterID := in.Voter.int(t)
				voter := voters[voterID]
				arbitration := in.Stage.int(t) == 1
				vote := formalEvidenceModelToVote(t, chain, in)
				reason := fmt.Sprintf("edge-%d", i)
				execHeight := node.height + 1
				require.Equal(t, model.Active, formalEvidenceActive(formalEvidenceProdChainID, execHeight),
					"execution height %d disagrees with model active=%v", execHeight, model.Active)
				require.Equal(t, model.Active, protocol.FinalizedEvidenceDepthActive(formalEvidenceProdChainID, execHeight))
				require.Equal(t, formalEvidenceKAt(formalEvidenceProdChainID, execHeight, chain),
					protocol.RechargeEvidenceDepthKAt(formalEvidenceProdChainID, execHeight, chain))
				require.Equal(t, model.Last.EvidenceOK, formalEvidenceAdmitAt(formalEvidenceProdChainID, execHeight, chain, arbitration, vote),
					"independent VM oracle disagrees with the model")
				if !arbitration && vote.VoteType == pb.WitnessVoteType_VOTE_PASS {
					prodOK := protocol.ValidateRechargeEvidenceAt(formalEvidenceProdChainID, execHeight, chain,
						vote.RechargeBlockHeight, vote.RechargeBlockHash, vote.ReferenceBlockHeight, vote.ReferenceBlockHash) == nil
					require.Equal(t, model.Last.EvidenceOK, prodOK, "protocol.ValidateRechargeEvidenceAt disagrees with model")
				}
				if in.Wallet && !arbitration {
					require.Equal(t, model.Last.WalletOK, formalEvidenceWalletAdmit(vote),
						"independent stateless wallet oracle disagrees with the model")
				} else {
					require.True(t, model.Last.WalletOK)
				}
				requestKey := keys.KeyRechargeRequest(requestID)
				voteKey := keys.KeyWitnessVote(requestID, voter)
				requestBefore, voteBefore := node.raw(requestKey), node.raw(voteKey)
				infoBefore := node.raw(keys.KeyWitnessInfo(voter))
				balanceBefore := node.fb(voter)
				var tx *pb.AnyTx
				switch {
				case in.Wallet && arbitration:
					t.Fatalf("the differential trace has no wallet arbitration ballot")
				case in.Wallet:
					tx = formalEvidenceWalletVoteOnChain(t, formalEvidenceProdChainID, formalEvidenceVoterSecret(voterID),
						requestID, vote, reason, execHeight+10, execHeight, model.Last.WalletOK)
					if !model.Last.WalletOK {
						require.Nil(t, tx)
						require.False(t, model.Last.Accepted)
						require.False(t, model.Last.BusinessWrite)
						require.False(t, model.Last.Refunded)
						require.Equal(t, balanceBefore, node.fb(voter), "stateless wallet rejection must not charge a fee")
						require.Equal(t, requestBefore, node.raw(requestKey))
						require.Equal(t, voteBefore, node.raw(voteKey))
						require.Equal(t, infoBefore, node.raw(keys.KeyWitnessInfo(voter)))
						break
					}
				case arbitration:
					tx = formalEvidenceArbitrationVoteOnChain(formalEvidenceProdChainID, fmt.Sprintf("fe-arb-ch-%d", caseNo), fmt.Sprintf("fe-arb-%d", caseNo), voter, vote, reason)
				default:
					tx = formalEvidenceNativeVoteOnChain(formalEvidenceProdChainID, requestID, voter, vote, reason)
				}
				if tx == nil {
					break
				}
				require.Equal(t, model.Last.EvidenceOK, formalEvidenceAdmitAt(formalEvidenceProdChainID, execHeight, chain, arbitration, formalEvidenceTxVote(tx)),
					"independent oracle disagrees with the model")
				receipts, err := node.commit(tx)
				require.NoError(t, err)
				require.Equal(t, execHeight, node.height)
				receipt := receipts[tx.GetTxId()]
				require.NotNil(t, receipt)
				require.Equal(t, model.Last.Accepted, receipt.Status == "SUCCEED", "status=%s err=%s", receipt.Status, receipt.Error)
				wantFee := "1000"
				if model.Last.Refunded {
					wantFee = "0"
				}
				require.Equal(t, wantFee, receipt.Fee)
				spent := new(big.Int).Sub(balanceBefore, node.fb(voter))
				require.Equal(t, wantFee, spent.String(), "only a rejected ballot keeps its runtime fee")
				account := &pb.Account{}
				require.True(t, node.decode(keys.KeyAccount(voter), account))
				require.EqualValues(t, 7, account.Nonce, "ballots never consume the account nonce")
				if !model.Last.Accepted {
					require.False(t, model.Last.BusinessWrite)
					require.Equal(t, requestBefore, node.raw(requestKey), "rejected ballot changed the request")
					require.Equal(t, voteBefore, node.raw(voteKey), "rejected ballot changed the stored position")
					require.Equal(t, infoBefore, node.raw(keys.KeyWitnessInfo(voter)))
					if arbitration {
						require.Empty(t, node.raw(keys.KeyArbitrationVoteRound(fmt.Sprintf("fe-arb-ch-%d", caseNo), 2, voter)))
					}
				} else if arbitration {
					require.NotEmpty(t, node.raw(keys.KeyArbitrationVoteRound(fmt.Sprintf("fe-arb-ch-%d", caseNo), 2, voter)))
				} else {
					stored := &pb.WitnessVote{}
					require.True(t, node.decode(voteKey, stored))
					require.Equal(t, tx.GetWitnessVoteTx().Vote.VoteType, stored.VoteType)
					formalEvidenceSameEvidence(t, tx.GetWitnessVoteTx().Vote, stored)
					request := &pb.RechargeRequest{}
					require.True(t, node.decode(requestKey, request))
					found := false
					for _, recorded := range request.Votes {
						if recorded.WitnessAddress == voter {
							formalEvidenceSameEvidence(t, tx.GetWitnessVoteTx().Vote, recorded)
							found = true
						}
					}
					require.True(t, found, "accepted ballot missing from request votes")
				}
			case 2:
				request := &pb.RechargeRequest{}
				require.True(t, node.decode(keys.KeyRechargeRequest(requestID), request))
				verdict := formalEvidenceVoteType(model.Last.Verdict.int(t))
				eligibility := formalEvidenceEligibility(t, request.OriginalPositions, verdict)
				wrong := map[int64]bool{}
				for _, address := range eligibility.Wrong {
					id, ok := voterIndex[address]
					require.True(t, ok, address)
					wrong[id] = true
				}
				want := map[int64]bool{}
				for _, id := range model.Slashed.Set {
					want[id.int(t)] = true
				}
				require.Equal(t, want, wrong, "production settlement kernel and model disagree on wrong positions")
				require.Equal(t, verdict == pb.WitnessVoteType_VOTE_PASS, model.Credited)
			case 3:
				require.Equal(t, states[i-1].CaseNo.int(t)+1, caseNo)
			case 4:
				                                                                      
				                                                                                    
				require.False(t, states[i-1].Active)
				require.True(t, model.Active)
				require.False(t, model.Last.PrevActive)
				require.Equal(t, formalEvidenceProdActivateHeight-1, node.height)
				require.False(t, protocol.FinalizedEvidenceDepthActive(formalEvidenceProdChainID, node.height))
				require.True(t, protocol.FinalizedEvidenceDepthActive(formalEvidenceProdChainID, node.height+1))
				                                                                                       
				for id, want := range model.stored(t) {
					if !want.Present || formalEvidenceVoteType(want.Choice.int(t)) != pb.WitnessVoteType_VOTE_PASS {
						continue
					}
					stored := &pb.WitnessVote{}
					require.True(t, node.decode(keys.KeyWitnessVote(requestID, voters[id]), stored))
					require.NoError(t, protocol.ValidateRechargeEvidenceAt(formalEvidenceProdChainID, node.height+1, chain,
						stored.RechargeBlockHeight, stored.RechargeBlockHash, stored.ReferenceBlockHeight, stored.ReferenceBlockHash))
				}
			default:
				t.Fatalf("unknown model edge kind")
			}
			                                                              
			for id, want := range model.stored(t) {
				stored := &pb.WitnessVote{}
				present := node.decode(keys.KeyWitnessVote(requestID, voters[id]), stored)
				require.Equal(t, want.Present, present, "voter %d", id)
				if !present {
					continue
				}
				require.Equal(t, formalEvidenceVoteType(want.Choice.int(t)), stored.VoteType)
				require.EqualValues(t, want.RechargeHeight.int(t), stored.RechargeBlockHeight)
				require.EqualValues(t, want.ReferenceHeight.int(t), stored.ReferenceBlockHeight)
				require.Equal(t, formalEvidenceHash(chain, want.RechargeHash.int(t), formalEvidenceRechargeSeed(id)), stored.RechargeBlockHash)
				require.Equal(t, formalEvidenceHash(chain, want.ReferenceHash.int(t), formalEvidenceReferenceSeed(id)), stored.ReferenceBlockHash)
			}
		})
	}
	charged := new(big.Int).Sub(node.fb(RuntimeFeePoolAccount), poolBefore)
	require.Equal(t, big.NewInt(1000*states[len(states)-1].ChargedFees.int(t)), charged)
}

                                                                             
                                                                               
func formalEvidenceEligibility(t *testing.T, positions []*pb.WitnessVote, verdict pb.WitnessVoteType) witness.ArbitrationRewardEligibility {
	t.Helper()
	in := witness.ArbitrationRewardInput{FinalVote: verdict, Original: positions, Fee: new(big.Int), Fine: new(big.Int), Challenged: true}
	base, err := witness.ArbitrationEligibility(in)
	require.NoError(t, err)
	for _, variant := range []func(*pb.WitnessVote){
		func(v *pb.WitnessVote) {
			v.RechargeBlockHeight, v.RechargeBlockHash, v.ReferenceBlockHeight, v.ReferenceBlockHash = 0, "", 0, ""
		},
		func(v *pb.WitnessVote) {
			v.RechargeBlockHeight, v.RechargeBlockHash = 1, strings.Repeat("ee", 32)
			v.ReferenceBlockHeight, v.ReferenceBlockHash = math.MaxUint64, strings.Repeat("ff", 32)
		},
	} {
		changed := make([]*pb.WitnessVote, 0, len(positions))
		for _, p := range positions {
			c := proto.Clone(p).(*pb.WitnessVote)
			variant(c)
			changed = append(changed, c)
		}
		other, err := witness.ArbitrationEligibility(witness.ArbitrationRewardInput{FinalVote: verdict, Original: changed,
			Fee: new(big.Int), Fine: new(big.Int), Challenged: true})
		require.NoError(t, err)
		require.Equal(t, base, other, "settlement eligibility must not read evidence")
	}
	return base
}

func formalEvidenceTxVote(tx *pb.AnyTx) *pb.WitnessVote {
	if vote := tx.GetWitnessVoteTx(); vote != nil {
		return vote.GetVote()
	}
	return tx.GetArbitrationVoteTx().GetVote()
}

                                                                              
                                                                            
                                                                                
                                                                    
                                                                              

type formalEvidenceMatrixCase struct {
	name        string
	arbitration bool
	                                                                                          
	expect func(k uint64) bool
	build  func(chain string, k uint64) *pb.WitnessVote
}

func formalEvidenceMatrixCases() []formalEvidenceMatrixCase {
	canon := func(chain string, seed byte) string { return formalEvidenceHash(chain, 0, seed) }
	pass := func(chain string, recharge, reference uint64) *pb.WitnessVote {
		return &pb.WitnessVote{VoteType: pb.WitnessVoteType_VOTE_PASS,
			RechargeBlockHeight: recharge, RechargeBlockHash: canon(chain, 0xab),
			ReferenceBlockHeight: reference, ReferenceBlockHash: canon(chain, 0xcd)}
	}
	depth := func(k uint64) uint64 {
		if k == 0 {
			return 6                                                                
		}
		return k
	}
	always := func(uint64) bool { return true }
	never := func(uint64) bool { return false }
	supported := func(k uint64) bool { return k > 0 }
	body := strings.Repeat("ab", 32)
	return []formalEvidenceMatrixCase{
		{"pass-depth-k-minus-1", false, never, func(c string, k uint64) *pb.WitnessVote { return pass(c, 100, 100+depth(k)-2) }},
		{"pass-depth-k", false, supported, func(c string, k uint64) *pb.WitnessVote { return pass(c, 100, 100+depth(k)-1) }},
		{"pass-depth-k-plus-1", false, supported, func(c string, k uint64) *pb.WitnessVote { return pass(c, 100, 100+depth(k)) }},
		{"pass-equal-heights", false, func(k uint64) bool { return k == 1 }, func(c string, k uint64) *pb.WitnessVote { return pass(c, 100, 100) }},
		{"pass-depth-63", false, func(k uint64) bool { return k > 0 && k <= 63 }, func(c string, k uint64) *pb.WitnessVote { return pass(c, 100, 162) }},
		{"pass-reference-below-recharge", false, never, func(c string, k uint64) *pb.WitnessVote { return pass(c, 100, 99) }},
		{"pass-zero-recharge-height", false, never, func(c string, k uint64) *pb.WitnessVote { return pass(c, 0, depth(k)+5) }},
		{"pass-zero-heights", false, never, func(c string, k uint64) *pb.WitnessVote { return pass(c, 0, 0) }},
		{"pass-missing-recharge-hash", false, never, func(c string, k uint64) *pb.WitnessVote {
			v := pass(c, 100, 100+depth(k))
			v.RechargeBlockHash = ""
			return v
		}},
		{"pass-missing-reference-hash", false, never, func(c string, k uint64) *pb.WitnessVote {
			v := pass(c, 100, 100+depth(k))
			v.ReferenceBlockHash = ""
			return v
		}},
		{"pass-missing-all", false, never, func(c string, k uint64) *pb.WitnessVote {
			return &pb.WitnessVote{VoteType: pb.WitnessVoteType_VOTE_PASS}
		}},
		{"pass-uppercase-recharge-hash", false, never, func(c string, k uint64) *pb.WitnessVote {
			v := pass(c, 100, 100+depth(k))
			v.RechargeBlockHash = formalEvidenceHash(c, 2, 0xab)
			return v
		}},
		{"pass-uppercase-reference-hash", false, never, func(c string, k uint64) *pb.WitnessVote {
			v := pass(c, 100, 100+depth(k))
			v.ReferenceBlockHash = formalEvidenceHash(c, 2, 0xcd)
			return v
		}},
		{"pass-short-recharge-hash", false, never, func(c string, k uint64) *pb.WitnessVote {
			v := pass(c, 100, 100+depth(k))
			v.RechargeBlockHash = formalEvidenceHash(c, 3, 0xab)
			return v
		}},
		{"pass-long-reference-hash", false, never, func(c string, k uint64) *pb.WitnessVote {
			v := pass(c, 100, 100+depth(k))
			v.ReferenceBlockHash += "c"
			return v
		}},
		{"pass-prefix-alias-recharge-hash", false, never, func(c string, k uint64) *pb.WitnessVote {
			v := pass(c, 100, 100+depth(k))
			v.RechargeBlockHash = formalEvidenceHash(c, 4, 0xab)
			return v
		}},
		{"pass-prefix-alias-reference-hash", false, never, func(c string, k uint64) *pb.WitnessVote {
			v := pass(c, 100, 100+depth(k))
			v.ReferenceBlockHash = formalEvidenceHash(c, 4, 0xcd)
			return v
		}},
		{"pass-uppercase-0X-prefix", false, never, func(c string, k uint64) *pb.WitnessVote {
			v := pass(c, 100, 100+depth(k))
			v.RechargeBlockHash = "0X" + body
			return v
		}},
		{"pass-whitespace-reference-hash", false, never, func(c string, k uint64) *pb.WitnessVote {
			v := pass(c, 100, 100+depth(k))
			v.ReferenceBlockHash = " " + v.ReferenceBlockHash[1:]
			return v
		}},
		{"pass-nonhex-recharge-hash", false, never, func(c string, k uint64) *pb.WitnessVote {
			v := pass(c, 100, 100+depth(k))
			v.RechargeBlockHash = formalEvidenceHash(c, 5, 0xab)
			return v
		}},
		{"pass-max-height-depth-k", false, supported, func(c string, k uint64) *pb.WitnessVote {
			return pass(c, math.MaxUint64-depth(k)+1, math.MaxUint64)
		}},
		{"pass-max-height-depth-k-minus-1", false, never, func(c string, k uint64) *pb.WitnessVote {
			if depth(k) == 1 {
				return pass(c, math.MaxUint64, math.MaxUint64-1)
			}
			return pass(c, math.MaxUint64-depth(k)+2, math.MaxUint64)
		}},
		{"fail-no-evidence", false, always, func(c string, k uint64) *pb.WitnessVote {
			return &pb.WitnessVote{VoteType: pb.WitnessVoteType_VOTE_FAIL}
		}},
		{"abstain-no-evidence", false, always, func(c string, k uint64) *pb.WitnessVote {
			return &pb.WitnessVote{VoteType: pb.WitnessVoteType_VOTE_ABSTAIN}
		}},
		{"fail-malformed-evidence", false, always, func(c string, k uint64) *pb.WitnessVote {
			return &pb.WitnessVote{VoteType: pb.WitnessVoteType_VOTE_FAIL, RechargeBlockHash: strings.ToUpper(body),
				ReferenceBlockHeight: 7, ReferenceBlockHash: "zz"}
		}},
		{"abstain-partial-evidence", false, always, func(c string, k uint64) *pb.WitnessVote {
			return &pb.WitnessVote{VoteType: pb.WitnessVoteType_VOTE_ABSTAIN, RechargeBlockHeight: 100}
		}},
		{"arbitration-pass-no-evidence", true, always, func(c string, k uint64) *pb.WitnessVote {
			return &pb.WitnessVote{VoteType: pb.WitnessVoteType_VOTE_PASS}
		}},
		{"arbitration-pass-malformed-evidence", true, always, func(c string, k uint64) *pb.WitnessVote {
			return &pb.WitnessVote{VoteType: pb.WitnessVoteType_VOTE_PASS, RechargeBlockHeight: 100,
				RechargeBlockHash: strings.ToUpper(body), ReferenceBlockHeight: 100}
		}},
	}
}

type formalEvidencePlan struct {
	phase, chain, name, witness, requestID, challengeID string
	height                                              uint64
	arbitration, admit                                  bool
	request                                             []byte
	tx                                                  *pb.AnyTx
}

func formalEvidenceMatrixFixture(t *testing.T) (StateView, []*formalEvidencePlan, []uint64) {
	t.Helper()
	fixture := newMemStateView()
	phases := []struct {
		name   string
		height uint64
	}{
		{"pre", formalEvidenceProdActivateHeight - 1},
		{"post", formalEvidenceProdActivateHeight},
	}
	var plans []*formalEvidencePlan
	total := int64(0)
	for _, ph := range phases {
		for _, chain := range formalEvidenceChains {
			k := formalEvidenceKAt(formalEvidenceProdChainID, ph.height, chain)
			require.Equal(t, k, protocol.RechargeEvidenceDepthKAt(formalEvidenceProdChainID, ph.height, chain))
			for i, c := range formalEvidenceMatrixCases() {
				p := &formalEvidencePlan{
					phase: ph.name, height: ph.height, chain: chain, name: c.name, arbitration: c.arbitration,
					witness:   fmt.Sprintf("fem-%s-%s-%02d", ph.name, chain, i),
					requestID: fmt.Sprintf("fem-req-%s-%s-%02d", ph.name, chain, i),
				}
				vote := c.build(chain, k)
				selected := []string{p.witness, "fem-x1", "fem-x2", "fem-x3", "fem-x4"}
				request := &pb.RechargeRequest{
					RequestId: p.requestID, NativeChain: chain, Status: pb.RechargeRequestStatus_RECHARGE_VOTING,
					Round: 1, CreateHeight: formalEvidenceProdActivateHeight - 100,
					DeadlineHeight: formalEvidenceProdActivateHeight + 5000, SelectedWitnesses: selected,
					ArbitrationProtocolVersion: protocol.ArbitrationProtocolVersion,
				}
				if c.arbitration {
					request.Status = pb.RechargeRequestStatus_RECHARGE_CHALLENGED
					p.challengeID = fmt.Sprintf("fem-ch-%s-%s-%02d", ph.name, chain, i)
					fixture.Set(keys.KeyChallengeRecord(p.challengeID), mustMarshalProto(t, &pb.ChallengeRecord{
						ChallengeId: p.challengeID, RequestId: p.requestID, Status: pb.ChallengeStatus_CHALLENGE_ACTIVE,
						DeadlineHeight: formalEvidenceProdActivateHeight + 5000, Arbitrators: selected[:4],
						ArbitrationRound: 1, BallotRound: 2, OrdinaryThresholdBps: 7500, OrdinaryCommitteeSizes: []uint32{4, 8, 16},
					}))
					p.tx = formalEvidenceArbitrationVoteOnChain(formalEvidenceProdChainID, p.challengeID, p.requestID, p.witness, vote, c.name)
				} else {
					vote.Round = 1
					p.tx = formalEvidenceNativeVoteOnChain(formalEvidenceProdChainID, p.requestID, p.witness, vote, c.name)
				}
				p.request = mustMarshalProto(t, request)
				fixture.Set(keys.KeyRechargeRequest(p.requestID), p.request)
				fixture.Set(keys.KeyAccount(p.witness), mustMarshalProto(t, &pb.Account{Address: p.witness, Nonce: 3}))
				SetBalance(fixture, p.witness, assetid.FB, &pb.TokenBalance{Balance: "100000"})
				total += 100000
				p.admit = formalEvidenceAdmitAt(formalEvidenceProdChainID, ph.height, chain, c.arbitration, formalEvidenceTxVote(p.tx))
				                                                                  
				require.Equal(t, c.expect(k), p.admit, "oracle disagrees with protocol statement: %s/%s/%s", ph.name, chain, c.name)
				plans = append(plans, p)
			}
		}
	}
	formalMetadataSeedGenesis(t, fixture, strconv.FormatInt(total, 10))
	return fixture, plans, []uint64{formalEvidenceProdActivateHeight - 1, formalEvidenceProdActivateHeight}
}

func formalEvidenceOtherChain(chain string) string {
	switch chain {
	case "btc":
		return "eth"
	case "trx":
		return "doge"
	case "doge":
		return "btc"
	default:
		return "trx"
	}
}

                                                                            
                                                                          
                                                                     
func poisonFormalEvidenceCache(plans []*formalEvidencePlan) func(*witness.Service) {
	return func(svc *witness.Service) {
		for _, p := range plans {
			stale := &pb.RechargeRequest{}
			if err := proto.Unmarshal(p.request, stale); err != nil {
				panic(err)
			}
			stale.NativeChain, stale.Round = formalEvidenceOtherChain(p.chain), 3
			stale.Votes = []*pb.WitnessVote{{RequestId: p.requestID, WitnessAddress: p.witness,
				VoteType: pb.WitnessVoteType_VOTE_PASS, Round: 3}}
			svc.LoadRequest(stale)
		}
	}
}

func TestFormalRechargeEvidenceAdmissionMatrix(t *testing.T) {
	fixture, plans, heights := formalEvidenceMatrixFixture(t)
	startHeight := formalEvidenceProdActivateHeight - 2
	nodeA := newFormalEvidenceNodeOnChain(t, formalEvidenceProdChainID, startHeight, fixture, "matrix-a", nil)
	nodeB := newFormalEvidenceNodeOnChain(t, formalEvidenceProdChainID, startHeight, fixture, "matrix-b", poisonFormalEvidenceCache(plans))
	poolBefore := nodeA.fb(RuntimeFeePoolAccount)
	receipts := map[string]*Receipt{}
	rejected := 0
	for _, height := range heights {
		var txs []*pb.AnyTx
		for _, p := range plans {
			if p.height == height {
				txs = append(txs, p.tx)
			}
		}
		gotA, err := nodeA.commit(txs...)
		require.NoError(t, err)
		gotB, err := nodeB.commit(txs...)
		require.NoError(t, err)
		require.Equal(t, height, nodeA.height)
		require.Equal(t, height, nodeB.height)
		                                                                           
		require.Equal(t, nodeA.manager.GetStateFingerprint(), nodeB.manager.GetStateFingerprint(), "height %d", height)
		for _, tx := range txs {
			a, b := gotA[tx.GetTxId()], gotB[tx.GetTxId()]
			require.NotNil(t, a)
			require.NotNil(t, b)
			require.Equal(t, [3]string{a.Status, a.Error, a.Fee}, [3]string{b.Status, b.Error, b.Fee})
			receipts[tx.GetTxId()] = a
		}
	}
	for _, p := range plans {
		t.Run(p.phase+"/"+p.chain+"/"+p.name, func(t *testing.T) {
			receipt := receipts[p.tx.GetTxId()]
			require.Equal(t, p.admit, receipt.Status == "SUCCEED", "status=%s err=%s", receipt.Status, receipt.Error)
			account := &pb.Account{}
			require.True(t, nodeA.decode(keys.KeyAccount(p.witness), account))
			require.EqualValues(t, 3, account.Nonce)
			voteKey := keys.KeyWitnessVote(p.requestID, p.witness)
			if !p.admit {
				require.Equal(t, "1000", receipt.Fee, "a rejected ballot is not refunded")
				require.Equal(t, "99000", nodeA.fb(p.witness).String())
				require.Equal(t, p.request, nodeA.raw(keys.KeyRechargeRequest(p.requestID)), "rejected ballot wrote the request")
				require.Empty(t, nodeA.raw(voteKey))
				require.Empty(t, nodeA.raw(keys.KeyWitnessInfo(p.witness)))
				return
			}
			require.Equal(t, "0", receipt.Fee, "an accepted duty ballot is refunded")
			require.Equal(t, "100000", nodeA.fb(p.witness).String())
			sent := formalEvidenceTxVote(p.tx)
			if p.arbitration {
				require.NotEmpty(t, nodeA.raw(keys.KeyArbitrationVoteRound(p.challengeID, 2, p.witness)))
				challenge := &pb.ChallengeRecord{}
				require.True(t, nodeA.decode(keys.KeyChallengeRecord(p.challengeID), challenge))
				require.Len(t, challenge.ArbitrationVotes, 1)
				return
			}
			stored := &pb.WitnessVote{}
			require.True(t, nodeA.decode(voteKey, stored))
			require.Equal(t, sent.VoteType, stored.VoteType)
			formalEvidenceSameEvidence(t, sent, stored)
			request := &pb.RechargeRequest{}
			require.True(t, nodeA.decode(keys.KeyRechargeRequest(p.requestID), request))
			require.Len(t, request.Votes, 1)
			formalEvidenceSameEvidence(t, sent, request.Votes[0])
			counts := map[pb.WitnessVoteType]uint32{
				pb.WitnessVoteType_VOTE_PASS: request.PassCount, pb.WitnessVoteType_VOTE_FAIL: request.FailCount,
				pb.WitnessVoteType_VOTE_ABSTAIN: request.AbstainCount,
			}
			require.EqualValues(t, 1, counts[sent.VoteType])
			require.EqualValues(t, 1, request.PassCount+request.FailCount+request.AbstainCount)
			if sent.VoteType != pb.WitnessVoteType_VOTE_ABSTAIN {
				require.Len(t, request.OriginalPositions, 1)
				formalEvidenceSameEvidence(t, sent, request.OriginalPositions[0])
			}
		})
		if !p.admit {
			rejected++
		}
	}
	charged := new(big.Int).Sub(nodeA.fb(RuntimeFeePoolAccount), poolBefore)
	require.Equal(t, big.NewInt(int64(1000*rejected)), charged, "pool keeps exactly the rejected ballots' fees")
	require.Greater(t, rejected, 200)
}

                                                                        
                                                                           
                                                                            
func TestFormalRechargeEvidenceChainSwitchMatrix(t *testing.T) {
	require.EqualValues(t, formalEvidenceLocalActivate, protocol.FinalizedEvidenceDepthActivationHeight(protocol.Local20ChainID))
	require.EqualValues(t, formalEvidenceProdActivateHeight, protocol.FinalizedEvidenceDepthActivationHeight(formalEvidenceProdChainID))
	require.Zero(t, protocol.FinalizedEvidenceDepthActivationHeight(0))
	require.Zero(t, protocol.FinalizedEvidenceDepthActivationHeight(99999))

	for _, tc := range []struct {
		chainID uint64
		heights []uint64
	}{
		{protocol.Local20ChainID, []uint64{0, 1, 2, 6000}},
		{formalEvidenceProdChainID, []uint64{0, 1, 5999, 6000, 6001, math.MaxUint64}},
		{0, []uint64{0, 1, 6000, math.MaxUint64}},
		{99999, []uint64{0, 1, 6000, math.MaxUint64}},
	} {
		for _, h := range tc.heights {
			require.Equal(t, formalEvidenceActive(tc.chainID, h), protocol.FinalizedEvidenceDepthActive(tc.chainID, h),
				"chain=%d height=%d", tc.chainID, h)
			for _, chain := range formalEvidenceChains {
				wantK := formalEvidenceKAt(tc.chainID, h, chain)
				require.Equal(t, wantK, protocol.RechargeEvidenceDepthKAt(tc.chainID, h, chain),
					"chainID=%d h=%d chain=%s", tc.chainID, h, chain)
				                                                           
				require.Equal(t, formalEvidenceKAt(0, 0, chain), protocol.RechargeEvidenceDepthK(chain))
				if wantK > 0 {
					h1, h2 := formalEvidenceHash(chain, 0, 0x11), formalEvidenceHash(chain, 0, 0x22)
					depth1Err := protocol.ValidateRechargeEvidenceAt(tc.chainID, h, chain, 100, h1, 100, h2)
					require.Equal(t, wantK == 1, depth1Err == nil, "depth=1 chainID=%d h=%d chain=%s", tc.chainID, h, chain)
					require.Error(t, protocol.ValidateRechargeEvidenceAt(tc.chainID, h, chain, 100, h1, 99, h2))
					require.Equal(t, formalEvidenceKAt(0, 0, chain) == 1,
						protocol.ValidateRechargeEvidence(chain, 100, h1, 100, h2) == nil)
				}
			}
		}
	}

	                                                                                                       
	runDry := func(svChainID, txChainID, execHeight uint64) string {
		sv := newMemStateView()
		sv.(*overlayStateView).BindNetworkChainID(svChainID)
		req := &pb.RechargeRequest{
			RequestId: "sw-req", NativeChain: "eth", Status: pb.RechargeRequestStatus_RECHARGE_VOTING,
			Round: 1, CreateHeight: 5900, DeadlineHeight: 11000,
			SelectedWitnesses: []string{"w1", "w2", "w3", "w4", "w5"},
			ArbitrationProtocolVersion: protocol.ArbitrationProtocolVersion,
		}
		sv.Set(keys.KeyRechargeRequest(req.RequestId), mustMarshalProto(t, req))
		vote := &pb.WitnessVote{
			VoteType: pb.WitnessVoteType_VOTE_PASS, Round: 1,
			RechargeBlockHeight: 100, RechargeBlockHash: formalEvidenceHash("eth", 0, 0x11),
			ReferenceBlockHeight: 100, ReferenceBlockHash: formalEvidenceHash("eth", 0, 0x22),
		}
		tx := formalEvidenceNativeVoteOnChain(txChainID, req.RequestId, "w1", vote, "switch")
		tx.GetBase().ExecutedHeight = execHeight
		_, rc, err := (&WitnessVoteTxHandler{}).DryRun(tx, sv)
		require.NoError(t, err)
		require.NotNil(t, rc)
		return rc.Status
	}
	require.Equal(t, "SUCCEED", runDry(formalEvidenceProdChainID, 0, formalEvidenceProdActivateHeight))
	require.Equal(t, "FAILED", runDry(formalEvidenceProdChainID, protocol.Local20ChainID, formalEvidenceProdActivateHeight-1))
	require.Equal(t, "FAILED", runDry(0, 0, formalEvidenceProdActivateHeight))
}

                                                                              
                                                                               
                                                              
                                                                              

func TestFormalRechargeEvidenceSettlementKernel(t *testing.T) {
	addresses := []string{"k1", "k2", "k3", "k4"}
	stances := []pb.WitnessVoteType{-1, pb.WitnessVoteType_VOTE_PASS, pb.WitnessVoteType_VOTE_FAIL, pb.WitnessVoteType_VOTE_ABSTAIN}
	evidence := []func(*pb.WitnessVote){
		func(*pb.WitnessVote) {},
		func(v *pb.WitnessVote) {
			v.RechargeBlockHeight, v.RechargeBlockHash = 100, strings.Repeat("ab", 32)
			v.ReferenceBlockHeight, v.ReferenceBlockHash = 101, strings.Repeat("cd", 32)
		},
		func(v *pb.WitnessVote) {
			v.RechargeBlockHeight, v.RechargeBlockHash = 7, "0x"+strings.Repeat("01", 32)
			v.ReferenceBlockHeight, v.ReferenceBlockHash = math.MaxUint64, "0x"+strings.Repeat("ef", 32)
		},
		func(v *pb.WitnessVote) {
			v.RechargeBlockHeight, v.RechargeBlockHash, v.ReferenceBlockHash = 0, "NOT-HEX", " "
		},
	}
	checked := 0
	for combo := 0; combo < 256; combo++ {
		for _, verdict := range []pb.WitnessVoteType{pb.WitnessVoteType_VOTE_PASS, pb.WitnessVoteType_VOTE_FAIL} {
			var baseE witness.ArbitrationRewardEligibility
			var basePlan *witness.ArbitrationRewardPlan
			for variant, spell := range evidence {
				var positions []*pb.WitnessVote
				pass, fail := map[string]bool{}, map[string]bool{}
				for i, address := range addresses {
					stance := stances[(combo>>(2*i))&3]
					if stance < 0 {
						continue
					}
					v := &pb.WitnessVote{RequestId: "kernel", WitnessAddress: address, VoteType: stance}
					if stance == pb.WitnessVoteType_VOTE_PASS {
						spell(v)
						pass[address] = true
					}
					if stance == pb.WitnessVoteType_VOTE_FAIL {
						fail[address] = true
					}
					positions = append(positions, v)
				}
				in := witness.ArbitrationRewardInput{FinalVote: verdict, Original: positions, Fee: big.NewInt(1003),
					Fine: big.NewInt(4007), Contributions: map[string]*big.Int{"contributor": big.NewInt(1000000000)},
					Challenged: true, ChallengeSuccess: verdict == pb.WitnessVoteType_VOTE_FAIL}
				e, err := witness.ArbitrationEligibility(in)
				require.NoError(t, err)
				plan, err := witness.BuildArbitrationRewardPlan(in)
				require.NoError(t, err)
				wrong := map[string]bool{}
				for _, a := range e.Wrong {
					wrong[a] = true
				}
				for _, a := range addresses {
					switch {
					case verdict == pb.WitnessVoteType_VOTE_FAIL && pass[a], verdict == pb.WitnessVoteType_VOTE_PASS && fail[a]:
						require.True(t, wrong[a], "combo=%d verdict=%s %s must be wrong", combo, verdict, a)
						require.NotContains(t, e.FeeRecipients, a)
						require.NotContains(t, e.FineRecipients, a)
					default:
						require.False(t, wrong[a], "combo=%d verdict=%s %s must not be wrong", combo, verdict, a)
					}
				}
				if variant == 0 {
					baseE, basePlan = e, plan
				} else {
					require.Equal(t, baseE, e, "evidence spelling changed eligibility")
					require.Equal(t, basePlan, plan, "evidence spelling changed money")
				}
				checked++
			}
		}
	}
	require.Equal(t, 256*2*4, checked)
}

                                                                         
                                                                              
func TestFormalRechargeEvidenceAutomationThresholdMatchesChain(t *testing.T) {
	threshold := witness.DefaultConfig().ConsensusThreshold
	require.EqualValues(t, 60, threshold, "model REQUIRED assumes the production 60% threshold")
	for n := uint32(1); n <= 256; n++ {
		required := (uint64(threshold)*uint64(n) + 99) / 100
		for p := uint32(0); p <= n; p++ {
			onChain := witness.DetermineConsensus(witness.CalculateVoteStats(p, 0, 0, n), threshold, false) == witness.ConsensusPass
			require.Equal(t, uint64(p) >= required, onChain, "n=%d pass=%d", n, p)
		}
	}
	var divergent []string
	for candidate := uint32(1); candidate <= 100; candidate++ {
	search:
		for n := uint32(1); n <= 256; n++ {
			required := (uint64(candidate)*uint64(n) + 99) / 100
			for p := uint32(0); p <= n; p++ {
				onChain := witness.DetermineConsensus(witness.CalculateVoteStats(p, 0, 0, n), candidate, false) == witness.ConsensusPass
				if (uint64(p) >= required) != onChain {
					divergent = append(divergent, fmt.Sprintf("%d%%(n=%d,p=%d)", candidate, n, p))
					break search
				}
			}
		}
	}
	t.Logf("non-production thresholds where float PassRatio differs from integer ceil (n<=256): %v", divergent)
}

                                                                              
                                                                          
                                                                               
                                                                               
                                                                      
                                                                              

type formalEvidenceFlowOutcome struct {
	Balances   map[string]string
	Stakes     map[string]string
	Slashed    map[string]uint64
	Reserved   map[string]string
	Supply     string
	Status     pb.RechargeRequestStatus
	FeeSettled bool
	Verdict    pb.WitnessVoteType
	Success    bool
	Settled    bool
	Escrow     string
	Court      []string
}

func runFormalEvidenceFinalFail(t *testing.T, variant int) formalEvidenceFlowOutcome {
	t.Helper()
	const requestID = "fe-flow"
	witnesses := make([]string, 0, 8)
	fixture := newMemStateView()
	supply := new(big.Int)
	addBalance := func(address, available, locked string) {
		SetBalance(fixture, address, assetid.FB, &pb.TokenBalance{Balance: available, WitnessLockedBalance: locked})
		for _, v := range []string{available, locked} {
			if v != "" {
				n, ok := new(big.Int).SetString(v, 10)
				require.True(t, ok)
				supply.Add(supply, n)
			}
		}
	}
	for i := 1; i <= 8; i++ {
		address := fmt.Sprintf("fe-w%d", i)
		witnesses = append(witnesses, address)
		stake := strconv.FormatInt(10000000000+int64(8-i)*100000000, 10)
		fixture.Set(keys.KeyAccount(address), mustMarshalProto(t, &pb.Account{Address: address}))
		fixture.Set(keys.KeyWitnessInfo(address), mustMarshalProto(t, &pb.WitnessInfo{
			Address: address, StakeAmount: stake, Status: pb.WitnessStatus_WITNESS_ACTIVE,
		}))
		addBalance(address, "100000000", stake)
	}
	for address, balance := range map[string]string{"fe-payer": "100000", "fe-contributor": "2000000000"} {
		fixture.Set(keys.KeyAccount(address), mustMarshalProto(t, &pb.Account{Address: address}))
		addBalance(address, balance, "")
	}
	formalMetadataSeedGenesis(t, fixture, supply.String())
	req := &pb.RechargeRequest{
		RequestId: requestID, RequesterAddress: "fe-payer", ReceiverAddress: "fe-receiver", RechargeFee: "103",
		NativeChain: "eth", NativeTxHash: "0x" + strings.Repeat("7a", 32), TokenAddress: assetid.ETH, Amount: "1000",
		Status: pb.RechargeRequestStatus_RECHARGE_VOTING, Round: 1, DeadlineHeight: 1000,
	}
	require.NoError(t, collectWitnessServiceFee(fixture, req, false))
	assignments := make([]WitnessCaseAssignment, 0, 4)
	for _, address := range witnesses[:4] {
		req.SelectedWitnesses = append(req.SelectedWitnesses, address)
		assignments = append(assignments, WitnessCaseAssignment{Address: address, Role: WitnessCaseRoleOriginal, Amount: WitnessCaseBondRaw})
	}
	require.NoError(t, reserveWitnessCaseCollateral(fixture, req, assignments, "3200000000"))
	require.NoError(t, setRechargeRequestWithIndexes(fixture, req, 3))
	node := newFormalEvidenceNode(t, fixture, fmt.Sprintf("flow-%d", variant), nil)

	                                                                       
	                                                                   
	var votes []*pb.AnyTx
	for i, address := range witnesses[:4] {
		vote := &pb.WitnessVote{VoteType: pb.WitnessVoteType_VOTE_PASS, Round: 1,
			RechargeBlockHeight: 1000, ReferenceBlockHeight: 1063,
			RechargeBlockHash:  "0x" + strings.Repeat(fmt.Sprintf("a%d", i), 32),
			ReferenceBlockHash: "0x" + strings.Repeat(fmt.Sprintf("c%d", i), 32)}
		if variant == 1 {
			vote.RechargeBlockHeight, vote.ReferenceBlockHeight = 777+uint64(i), 9000
			vote.RechargeBlockHash = "0x" + strings.Repeat(fmt.Sprintf("e%d", i), 32)
			vote.ReferenceBlockHash = "0x" + strings.Repeat(fmt.Sprintf("f%d", i), 32)
		}
		votes = append(votes, formalEvidenceNativeVote(requestID, address, vote, "original witness"))
	}
	receipts, err := node.commit(votes...)
	require.NoError(t, err)
	for _, tx := range votes {
		require.Equal(t, "SUCCEED", receipts[tx.GetTxId()].Status, receipts[tx.GetTxId()].Error)
	}
	stored := &pb.RechargeRequest{}
	require.True(t, node.decode(keys.KeyRechargeRequest(requestID), stored))
	require.Equal(t, pb.RechargeRequestStatus_RECHARGE_CONSENSUS_PASS, stored.Status)
	require.Len(t, stored.OriginalPositions, 4)
	for _, position := range stored.OriginalPositions {
		require.NotZero(t, position.RechargeBlockHeight, "frozen original positions keep their evidence")
	}
	_, err = node.commit()                                                     
	require.NoError(t, err)
	require.True(t, node.decode(keys.KeyRechargeRequest(requestID), stored))
	require.Equal(t, pb.RechargeRequestStatus_RECHARGE_CHALLENGE_PERIOD, stored.Status)

	fund := &pb.AnyTx{Content: &pb.AnyTx_WitnessChallengeTx{WitnessChallengeTx: &pb.WitnessChallengeTx{
		Base:      &pb.BaseMessage{FromAddress: "fe-contributor", Fee: "1000", ChainId: formalWalletActionChain},
		RequestId: requestID, StakeAmount: "1000000000", Reason: "committed evidence review",
	}}}
	fund.GetBase().TxId = fund.GenerateTxID()
	receipts, err = node.commit(fund)
	require.NoError(t, err)
	require.Equal(t, "SUCCEED", receipts[fund.GetTxId()].Status, receipts[fund.GetTxId()].Error)
	require.True(t, node.decode(keys.KeyRechargeRequest(requestID), stored))
	require.NotEmpty(t, stored.ChallengeId)
	challengeKey := keys.KeyChallengeRecord(stored.ChallengeId)
	challenge := &pb.ChallengeRecord{}
	for i := 0; i < 64; i++ {
		require.True(t, node.decode(challengeKey, challenge))
		if challenge.Status == pb.ChallengeStatus_CHALLENGE_ACTIVE && len(challenge.Arbitrators) >= 3 {
			break
		}
		_, err = node.commit()
		require.NoError(t, err)
	}
	require.Equal(t, pb.ChallengeStatus_CHALLENGE_ACTIVE, challenge.Status, "arbitration selection did not start")
	var ballots []*pb.AnyTx
	for _, arbitrator := range challenge.Arbitrators[:3] {
		ballot := &pb.AnyTx{Content: &pb.AnyTx_ArbitrationVoteTx{ArbitrationVoteTx: &pb.ArbitrationVoteTx{
			Base:        &pb.BaseMessage{FromAddress: arbitrator, Fee: "1000", ChainId: formalWalletActionChain},
			ChallengeId: challenge.ChallengeId, BallotRound: challenge.BallotRound,
			Vote: &pb.WitnessVote{RequestId: requestID, WitnessAddress: arbitrator,
				VoteType: pb.WitnessVoteType_VOTE_FAIL, BallotRound: challenge.BallotRound},
		}}}
		ballot.GetBase().TxId = ballot.GenerateTxID()
		ballots = append(ballots, ballot)
	}
	receipts, err = node.commit(ballots...)
	require.NoError(t, err)
	for _, tx := range ballots {
		require.Equal(t, "SUCCEED", receipts[tx.GetTxId()].Status, receipts[tx.GetTxId()].Error)
	}

	final := &pb.RechargeRequest{}
	if !node.decode(keys.KeyRechargeRequest(requestID), final) || len(final.OriginalPositions) == 0 {
		require.True(t, node.decode(keys.KeyArchiveRechargeRequest(requestID), final))
	}
	settled := &pb.ChallengeRecord{}
	if !node.decode(keys.KeyArchiveChallengeRecord(challenge.ChallengeId), settled) {
		require.True(t, node.decode(challengeKey, settled))
	}
	                                                                       
	require.Equal(t, pb.RechargeRequestStatus_RECHARGE_REJECTED, final.Status)
	require.Empty(t, node.raw(keys.KeyRechargeCredited(requestID)))
	require.Empty(t, node.raw(keys.KeyBalance("fe-receiver", assetid.ETH)))
	require.Len(t, final.OriginalPositions, 4)
	for _, position := range final.OriginalPositions {
		require.Equal(t, pb.WitnessVoteType_VOTE_PASS, position.VoteType)
		require.NotEmpty(t, position.RechargeBlockHash)
	}
	out := formalEvidenceFlowOutcome{Balances: map[string]string{}, Stakes: map[string]string{}, Slashed: map[string]uint64{},
		Reserved: map[string]string{}, Status: final.Status, FeeSettled: final.FeeSettled, Verdict: settled.FinalVote,
		Success: settled.ChallengeSuccess, Settled: settled.Settled, Escrow: settled.StakeAmount, Court: settled.Arbitrators}
	for _, address := range append(append([]string(nil), witnesses...), "fe-payer", "fe-contributor", WitnessFeePoolAccount, RuntimeFeePoolAccount) {
		out.Balances[address] = node.fb(address).String()
	}
	for i, address := range witnesses {
		info := &pb.WitnessInfo{}
		require.True(t, node.decode(keys.KeyWitnessInfo(address), info))
		out.Stakes[address], out.Slashed[address], out.Reserved[address] = info.StakeAmount, info.SlashedCount, info.ReservedStakeAmount
		if i < 4 {
			require.EqualValues(t, 1, info.SlashedCount, "original PASS %s must be penalized", address)
			want := new(big.Int).Sub(big.NewInt(10000000000+int64(8-i-1)*100000000), big.NewInt(1000000000))
			require.Equal(t, want.String(), info.StakeAmount, address)
		}
	}
	token := &pb.Token{}
	require.True(t, node.decode(keys.KeyToken(assetid.FB), token))
	out.Supply = token.TotalSupply
	return out
}

func TestFormalRechargeEvidenceFinalFailRejectsWithoutCredit(t *testing.T) {
	first := runFormalEvidenceFinalFail(t, 0)
	require.Equal(t, pb.WitnessVoteType_VOTE_FAIL, first.Verdict)
	require.True(t, first.Success)
	require.True(t, first.Settled)
	require.True(t, first.FeeSettled)
	require.Equal(t, "0", first.Escrow)
	second := runFormalEvidenceFinalFail(t, 1)
	require.Equal(t, first, second, "settlement must not depend on the committed evidence content")
}
