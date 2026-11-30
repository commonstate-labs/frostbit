package vm

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"dex/assetid"
	"dex/formal/itftrace"
	"dex/keys"
	"dex/pb"
	"dex/rent"
	"dex/txverify"
	"dex/utils"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/btcsuite/btcd/btcutil"
	"github.com/btcsuite/btcd/btcutil/bech32"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
)

const (
	formalCanonicalChain = uint64(61729)
	formalCanonicalBTC   = "bc1qw508d6qejxtdg4y5r3zarvary0c5xw7kv8f3t4"
)

type formalCanonicalObservation struct {
	Edge  formalWalletActionInt
	Input struct {
		Kind, Sender, Target, RentOwner formalWalletActionInt
		Signer, Exact, SameChain        bool
	}
	Admitted, RentManaged bool
}

func formalCanonicalKey(t *testing.T, secret byte) *ecdsa.PrivateKey {
	t.Helper()
	key, err := crypto.ToECDSA(append(make([]byte, 31), secret))
	require.NoError(t, err)
	return key
}

func formalCanonicalFormats(t *testing.T, key *ecdsa.PrivateKey) []string {
	t.Helper()
	address := strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())
	words, err := bech32.ConvertBits(btcutil.Hash160(crypto.CompressPubkey(&key.PublicKey)), 8, 5, true)
	require.NoError(t, err)
	legacy, err := bech32.Encode("fbc", append([]byte{0}, words...))
	require.NoError(t, err)
	return []string{
		address, legacy, "0x" + strings.ToUpper(address[2:]), "0xg" + address[3:],
		rent.RecycleFundAccount, formalCanonicalBTC, "", "0x0",
	}
}

func formalCanonicalTx(t *testing.T, kind uint64, base *pb.BaseMessage, target string) *pb.AnyTx {
	t.Helper()
	switch kind {
	case 0:
		return &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: base, To: target, TokenAddress: assetid.FB, Amount: "1",
		}}}
	case 1:
		return &pb.AnyTx{Content: &pb.AnyTx_MintTokenTx{MintTokenTx: &pb.MintTokenTx{Base: base, TokenAddr: assetid.ETHUSDT, To: target}}}
	case 2:
		return &pb.AnyTx{Content: &pb.AnyTx_FreezeTx{FreezeTx: &pb.FreezeTx{Base: base, TokenAddr: assetid.ETHUSDT, TargetAddr: target}}}
	case 3:
		return &pb.AnyTx{Content: &pb.AnyTx_TransferOwnershipTx{TransferOwnershipTx: &pb.TransferOwnershipTx{Base: base, TokenAddr: assetid.ETHUSDT, NewOwner: target}}}
	case 4, 5:
		chain := "btc"
		if kind == 5 {
			chain = "eth"
		}
		return &pb.AnyTx{Content: &pb.AnyTx_WitnessRequestTx{WitnessRequestTx: &pb.WitnessRequestTx{
			Base: base, NativeChain: chain, ReceiverAddress: target,
		}}}
	case 6:
		return &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawRequestTx{FrostWithdrawRequestTx: &pb.FrostWithdrawRequestTx{Base: base, Chain: "btc", Asset: assetid.BTC, To: target}}}
	case 7:
		return &pb.AnyTx{Content: &pb.AnyTx_SetReferrerTx{SetReferrerTx: &pb.SetReferrerTx{Base: base, ReferrerAddress: target}}}
	case 8:
		return &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: &pb.MinerTx{Base: base, RewardAddress: target}}}
	default:
		t.Fatalf("unknown formal canonical address action %d", kind)
		return nil
	}
}

                                                                             
func formalSignCanonicalTx(t *testing.T, tx *pb.AnyTx, key *ecdsa.PrivateKey, public []byte) {
	t.Helper()
	base := tx.GetBase()
	base.PublicKeys = &pb.PublicKeys{Keys: map[int32][]byte{
		int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): public,
	}}
	base.TxId = tx.GenerateTxID()
	digest := sha256.Sum256([]byte(base.TxId))
	signature, err := crypto.Sign(digest[:], key)
	require.NoError(t, err)
	base.Signature = signature[:64]
}

func TestFormalCanonicalAccountAddressITF(t *testing.T) {
	pattern := os.Getenv("DEX_FORMAL_ITF_CANONICAL_ACCOUNT_ADDRESS")
	if pattern == "" {
		t.Skip("formal/formal_canonical_account_address.ps1 supplies the model ITF")
	}
	paths, err := filepath.Glob(pattern)
	require.NoError(t, err)
	require.Len(t, paths, 1)
	trace, err := itftrace.Load(paths[0])
	require.NoError(t, err)
	require.Len(t, trace.States, 36)
	signer := formalCanonicalKey(t, 0x42)
	other := formalCanonicalKey(t, 0x43)
	senders := formalCanonicalFormats(t, signer)
	targets := formalCanonicalFormats(t, other)
	for index, row := range trace.States[1:] {
		var observation formalCanonicalObservation
		raw, err := json.Marshal(row.Values)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &observation))
		require.EqualValues(t, index+1, observation.Edge.uint64(t))
		t.Run(fmt.Sprintf("edge-%d", index+1), func(t *testing.T) {
			input := observation.Input
			base := &pb.BaseMessage{ChainId: formalCanonicalChain, FromAddress: senders[input.Sender.uint64(t)], Nonce: 1}
			if !input.SameChain {
				base.ChainId = 50120
			}
			key := signer
			if !input.Signer {
				key = other
			}
			tx := formalCanonicalTx(t, input.Kind.uint64(t), base, targets[input.Target.uint64(t)])
			formalSignCanonicalTx(t, tx, key, crypto.CompressPubkey(&key.PublicKey))
			if !input.Exact {
				tx.GetTransaction().Amount = "2"
				require.Error(t, txverify.Verify(tx, formalCanonicalChain))
				base.TxId = tx.GenerateTxID()
			}
			require.Equal(t, observation.Admitted, txverify.Verify(tx, formalCanonicalChain) == nil)
			if !input.SameChain {
				base.ChainId = formalCanonicalChain
				base.TxId = tx.GenerateTxID()
				require.Error(t, txverify.Verify(tx, formalCanonicalChain))
			}
			require.Equal(t, observation.RentManaged, rent.IsRentManagedAccount(targets[input.RentOwner.uint64(t)]))
		})
	}
}

func TestFormalCanonicalAccountAddressSecpKeyEncodings(t *testing.T) {
	key := formalCanonicalKey(t, 0x42)
	address := formalCanonicalFormats(t, key)[0]
	for _, encoded := range [][]byte{crypto.CompressPubkey(&key.PublicKey), crypto.FromECDSAPub(&key.PublicKey)} {
		derived, err := utils.AddressFromSecp256k1PubKey(encoded)
		require.NoError(t, err)
		require.Equal(t, address, derived)
		base := &pb.BaseMessage{ChainId: formalCanonicalChain, FromAddress: address, Nonce: 1}
		target := formalCanonicalFormats(t, formalCanonicalKey(t, 0x43))[0]
		tx := formalCanonicalTx(t, 0, base, target)
		formalSignCanonicalTx(t, tx, key, encoded)
		require.NoError(t, txverify.Verify(tx, formalCanonicalChain))
	}
	for _, invalid := range [][]byte{nil, append([]byte{2}, make([]byte, 32)...), append([]byte{4}, make([]byte, 64)...)} {
		_, err := utils.AddressFromSecp256k1PubKey(invalid)
		require.Error(t, err)
	}
}

func TestFormalCanonicalAccountAddressBTCBinding(t *testing.T) {
	key := formalCanonicalKey(t, 0x42)
	addresses := formalCanonicalFormats(t, key)
	x := crypto.CompressPubkey(&key.PublicKey)[1:]
	tag := sha256.Sum256([]byte("TapTweak"))
	                                                                         
	                                                             
	for _, address := range addresses[:3] {
		h := sha256.New()
		h.Write(tag[:])
		h.Write(tag[:])
		h.Write(x)
		h.Write([]byte(address))
		expected := new(big.Int).SetBytes(h.Sum(nil))
		expected.Mod(expected, crypto.S256().Params().N)
		require.Equal(t, expected.FillBytes(make([]byte, 32)), utils.ComputeUserTweak(x, address))
	}
}

func TestFormalCanonicalAccountAddressRentRecovery(t *testing.T) {
	addresses := formalCanonicalFormats(t, formalCanonicalKey(t, 0x42))
	exempt := formalCanonicalFormats(t, formalCanonicalKey(t, 0x43))[0]
	fixture := newMemStateView()
	for _, owner := range addresses[:6] {
		fixture.Set(keys.KeyAccount(owner), mustMarshalProto(t, &pb.Account{Address: owner}))
		SetBalance(fixture, owner, assetid.FB, &pb.TokenBalance{Balance: "300000000"})
	}
	fixture.Set(keys.KeyAccount(exempt), mustMarshalProto(t, &pb.Account{Address: exempt}))
	SetBalance(fixture, exempt, assetid.FB, &pb.TokenBalance{Balance: "1000000000"})
	probe := &overlayRentScanProbe{base: make(map[string][]byte)}
	for _, op := range fixture.Diff() {
		probe.base[op.Key] = op.Value
	}
	sv := newOverlayRentSchedulerStateView(probe)
	store := rentStateViewStore{sv: sv}
	runtime := rent.NewRuntime(store, rent.WithRuntimeSweepBudget(64, 64))
	require.NoError(t, runtime.ProcessBlock(1, append(addresses[:6:6], exempt)))
	for index, owner := range addresses[:6] {
		_, exists, err := sv.Get(keys.KeyRentState(owner))
		require.NoError(t, err)
		require.Equal(t, index == 0, exists, owner)
	}
	_, exists, err := sv.Get(keys.KeyRentState(exempt))
	require.NoError(t, err)
	require.False(t, exists)
	const expiry = 3_000_001
	_, exists, err = sv.Get(keys.KeyRentExpiry(expiry, addresses[0]))
	require.NoError(t, err)
	require.True(t, exists)
	require.NoError(t, runtime.ProcessBlock(expiry, nil))
	require.Equal(t, "0", GetBalance(sv, addresses[0], assetid.FB).Balance)
	for _, index := range []int{1, 2, 3, 5} {
		require.Equal(t, "300000000", GetBalance(sv, addresses[index], assetid.FB).Balance)
	}
	require.Equal(t, "1000000000", GetBalance(sv, exempt, assetid.FB).Balance)
	require.Equal(t, "600000000", GetBalance(sv, rent.RecycleFundAccount, assetid.FB).Balance)
	_, exists, err = sv.Get(keys.KeyRentState(rent.RecycleFundAccount))
	require.NoError(t, err)
	require.False(t, exists)
}
