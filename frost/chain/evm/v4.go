package evm

import (
	"bytes"
	"fmt"
	"math/big"

	"dex/frost/chain"
	"dex/frost/core/curve"
	frostcore "dex/frost/core/frost"
	"dex/pb"

	"github.com/btcsuite/btcd/btcec/v2"
)

const (
	                                                                       
	AuthorityProtocolV3 uint32 = 3
	                                                                                             
	AuthorityProtocolV4 uint32 = 4

	                                                                  
	WithdrawDomainV4String = "DEX_VAULT_MIXED_WITHDRAW_BATCH_V4"
	                                                                  
	HandoverDomainV4String = "DEX_VAULT_AUTHORITY_HANDOVER_V4"

	                                                                           
	SchnorrEVMSigSize = 64
	                                                                                       
	HandoverV4ProofSize = 128

	withdrawBatchV4Signature              = "withdrawBatch((bytes32,uint256,address,uint256,uint256,address[],(bytes32,address,address,uint256,uint256)[]),(uint256,uint256),(uint256,uint256))"
	withdrawBatchWithHandoversV4Signature = "withdrawBatchWithHandovers((bytes32,uint256,address,uint256,uint256,address[],(bytes32,address,address,uint256,uint256)[]),(uint256,uint256),(uint256,uint256),(uint256,uint256,uint256,uint256,uint256,uint256,uint256,uint256)[])"
	catchUpAuthorityV4Signature           = "catchUpAuthority((uint256,uint256,uint256,uint256,uint256,uint256,uint256,uint256)[])"
	receiveSweepFromLegacyVaultSignature  = "receiveSweepFromLegacyVault(bytes,address[])"

	handoverCertV4WordCount = 8
	handoverCertV4ByteSize  = handoverCertV4WordCount * evmWordSize             
)

var (
	                                                                       
	WithdrawDomainV4 = keccak256Fixed32(WithdrawDomainV4String)
	                                                                     
	HandoverDomainV4 = keccak256Fixed32(HandoverDomainV4String)
)

func keccak256Fixed32(s string) [32]byte {
	var out [32]byte
	copy(out[:], keccak256([]byte(s)))
	return out
}

                                                                              
func WithdrawBatchV4MethodID() []byte {
	return append([]byte(nil), keccak256([]byte(withdrawBatchV4Signature))[:4]...)
}

                                                                                                        
func WithdrawBatchWithHandoversV4MethodID() []byte {
	return append([]byte(nil), keccak256([]byte(withdrawBatchWithHandoversV4Signature))[:4]...)
}

                                                                                    
func CatchUpAuthorityV4MethodID() []byte {
	return append([]byte(nil), keccak256([]byte(catchUpAuthorityV4Signature))[:4]...)
}

                                                                                                        
func ReceiveSweepFromLegacyVaultMethodID() []byte {
	return append([]byte(nil), keccak256([]byte(receiveSweepFromLegacyVaultSignature))[:4]...)
}

func handoverProofMethodIDV4() []byte {
	return append([]byte(nil), HandoverDomainV4[:4]...)
}

                                                                                               
                                                                                                                        
func CanonicalEVMSecp256k1PublicKey(pub []byte) ([]byte, error) {
	var px []byte
	switch len(pub) {
	case 32:
		px = pub
	case btcec.PubKeyBytesLenCompressed:                       
		parsed, err := btcec.ParsePubKey(pub)
		if err != nil {
			return nil, ErrInvalidPublicKey
		}
		px = make([]byte, 32)
		parsed.X().FillBytes(px)
	case 64:               
		uncompressed := make([]byte, 65)
		uncompressed[0] = 0x04
		copy(uncompressed[1:], pub)
		parsed, err := btcec.ParsePubKey(uncompressed)
		if err != nil {
			return nil, ErrInvalidPublicKey
		}
		px = make([]byte, 32)
		parsed.X().FillBytes(px)
	default:
		return nil, ErrInvalidPublicKey
	}
	if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(px); err != nil {
		return nil, ErrInvalidPublicKey
	}
	out := make([]byte, 32)
	copy(out, px)
	return out, nil
}

type evmSchnorrSignature struct {
	E *big.Int
	S *big.Int
}

func parseEVMSchnorrSignature(signature []byte) (*evmSchnorrSignature, error) {
	if len(signature) != SchnorrEVMSigSize {
		return nil, ErrInvalidSignature
	}
	n := curve.NewSecp256k1Group().Order()
	e := new(big.Int).SetBytes(signature[:32])
	s := new(big.Int).SetBytes(signature[32:64])
	if e.Sign() <= 0 || e.Cmp(n) >= 0 || s.Sign() <= 0 || s.Cmp(n) >= 0 {
		return nil, ErrInvalidSignature
	}
	return &evmSchnorrSignature{E: e, S: s}, nil
}

                                                                                                             
func VerifySignatureV4(groupPubkey, msg, signature []byte) (valid bool, err error) {
	if len(signature) != SchnorrEVMSigSize {
		return false, ErrInvalidSignature
	}
	if len(msg) != 32 {
		return false, ErrInvalidMessage
	}
	canonical, err := CanonicalEVMSecp256k1PublicKey(groupPubkey)
	if err != nil {
		return false, err
	}
	if _, err := parseEVMSchnorrSignature(signature); err != nil {
		return false, err
	}
	defer func() {
		if r := recover(); r != nil {
			valid = false
			err = fmt.Errorf("signature verification panic: %v", r)
		}
	}()
	return frostcore.Verify(pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, canonical, msg, signature)
}

                                                                 
func VerifySignatureForAlgo(algo pb.SignAlgo, groupPubkey, msg, signature []byte) (bool, error) {
	switch algo {
	case pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM:
		return VerifySignatureV4(groupPubkey, msg, signature)
	case pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128:
		return NewETHAdapter().VerifySignature(groupPubkey, msg, signature)
	default:
		return false, ErrInvalidTemplateData
	}
}

                                                                                                                                          
func BuildMigrationTemplateV4(p MigrationV2Params) (*chain.TemplateResult, *EVMTemplate, error) {
	if p.ChainID == 0 || p.DexChainID == 0 || p.OldEpoch == 0 || p.OldEpoch == ^uint64(0) || p.NewEpoch != p.OldEpoch+1 {
		return nil, nil, ErrInvalidTemplateData
	}
	pub, err := CanonicalEVMSecp256k1PublicKey(p.NewGroupPubkey)
	if err != nil {
		return nil, nil, err
	}
	guardian, err := CanonicalEVMSecp256k1PublicKey(p.GuardianPubkey)
	if err != nil || len(p.GuardianPubkey) != 32 || !bytes.Equal(guardian, p.GuardianPubkey) || bytes.Equal(pub, guardian) {
		return nil, nil, ErrInvalidPublicKey
	}
	cutoff, err := ParseBatchSeq(p.FrozenNextBatchSeq)
	if err != nil {
		return nil, nil, err
	}
	payload := make([]byte, 0, 128)
	payload = append(payload, pub...)
	payload = append(payload, abiUintWord(new(big.Int).SetUint64(p.NewEpoch))...)
	payload = append(payload, abiUintWord(cutoff)...)
	payload = append(payload, abiUintWord(new(big.Int).SetUint64(p.DexChainID))...)
	result, err := NewEVMAdapterWithAlgo(p.Chain, p.ChainID, chain.SignAlgoEVMV4).BuildWithdrawTemplate(chain.WithdrawTemplateParams{
		Chain:             chain.NormalizeChain(p.Chain),
		VaultID:           p.VaultID,
		KeyEpoch:          p.OldEpoch,
		ContractAddr:      p.ContractAddr,
		MethodID:          handoverProofMethodIDV4(),
		Payload:           payload,
		Nonce:             p.NewEpoch,
		AuthorityProtocol: AuthorityProtocolV4,
		DexChainID:        p.DexChainID,
		GuardianPubkey:    guardian,
	})
	if err != nil {
		return nil, nil, err
	}
	template, err := FromJSON(result.TemplateData)
	return result, template, err
}

func (t *EVMTemplate) isHandoverProofV4() bool {
	return t != nil && t.AuthorityProtocol == AuthorityProtocolV4 && len(t.Outputs) == 0 && len(t.Payload) == 128 && bytes.Equal(t.MethodID, handoverProofMethodIDV4())
}

                                                                      
                                                                                                               
func (t *EVMTemplate) handoverProofMessageV4() ([]byte, error) {
	if !t.isHandoverProofV4() || t.ChainID == 0 || t.KeyEpoch == 0 || t.KeyEpoch == ^uint64(0) || t.Nonce != t.KeyEpoch+1 {
		return nil, ErrInvalidTemplateData
	}
	pub, err := CanonicalEVMSecp256k1PublicKey(t.Payload[:32])
	if err != nil || !bytes.Equal(pub, t.Payload[:32]) || bytes.Equal(pub, t.GuardianPubkey) {
		return nil, ErrInvalidPublicKey
	}
	next := new(big.Int).SetBytes(t.Payload[32:64])
	cutoff := new(big.Int).SetBytes(t.Payload[64:96])
	dex := new(big.Int).SetBytes(t.Payload[96:128])
	if !next.IsUint64() || next.Uint64() != t.Nonce || !dex.IsUint64() || dex.Sign() == 0 || cutoff.Sign() == 0 {
		return nil, ErrInvalidTemplateData
	}
	addr, err := abiAddressWord(t.ContractAddr)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, 8*evmWordSize)
	out = append(out, HandoverDomainV4[:]...)
	out = append(out, t.Payload[96:128]...)
	out = append(out, abiUintWord(new(big.Int).SetUint64(t.ChainID))...)
	out = append(out, addr...)
	out = append(out, abiUintWord(new(big.Int).SetUint64(t.KeyEpoch))...)
	out = append(out, t.Payload[32:64]...)
	out = append(out, t.Payload[:32]...)
	out = append(out, t.Payload[64:96]...)
	return out, nil
}

func abiEncodeDualWithdrawBatchCallV4(method, batch []byte, signature, guardian *evmSchnorrSignature) []byte {
	tuple := batch[32:]
	out := make([]byte, 0, 4+5*evmWordSize+len(tuple))
	out = append(out, method...)
	out = append(out, abiUintWord(big.NewInt(5*evmWordSize))...)                
	out = append(out, abiUintWord(signature.E)...)
	out = append(out, abiUintWord(signature.S)...)
	out = append(out, abiUintWord(guardian.E)...)
	out = append(out, abiUintWord(guardian.S)...)
	return append(out, tuple...)
}

                                                                                                                                 
func DecodeWithdrawBatchV4Call(raw []byte) (opSig, guardianSig, batchMessage []byte, err error) {
	if len(raw) < 4+5*evmWordSize || !bytes.Equal(raw[:4], WithdrawBatchV4MethodID()) {
		return nil, nil, nil, fmt.Errorf("invalid V4 withdrawBatch calldata")
	}
	words := raw[4:]
	if new(big.Int).SetBytes(words[:32]).Cmp(big.NewInt(5*evmWordSize)) != 0 {
		return nil, nil, nil, fmt.Errorf("invalid V4 withdrawBatch batch offset")
	}
	op := append([]byte(nil), words[32:96]...)
	guard := append([]byte(nil), words[96:160]...)
	if _, err := parseEVMSchnorrSignature(op); err != nil {
		return nil, nil, nil, err
	}
	if _, err := parseEVMSchnorrSignature(guard); err != nil {
		return nil, nil, nil, err
	}
	msg := make([]byte, 0, evmWordSize+len(words[160:]))
	msg = append(msg, abiUintWord(big.NewInt(evmWordSize))...)
	msg = append(msg, words[160:]...)
	return op, guard, msg, nil
}

func encodeHandoverCertificatesV4(certs []SignedHandover, guardianPubkey []byte) ([]byte, [][]byte, [][]byte, error) {
	if len(certs) > MaxHandoversPerCall {
		return nil, nil, nil, ErrInvalidTemplateData
	}
	encoded := make([]byte, 0, evmWordSize+len(certs)*handoverCertV4ByteSize)
	encoded = append(encoded, abiUintWord(new(big.Int).SetUint64(uint64(len(certs))))...)
	opSigs := make([][]byte, 0, len(certs))
	guardSigs := make([][]byte, 0, len(certs))
	for i, c := range certs {
		if c.FromEpoch == 0 || c.FromEpoch == ^uint64(0) || c.ToEpoch != c.FromEpoch+1 || (i > 0 && certs[i-1].ToEpoch != c.FromEpoch) {
			return nil, nil, nil, ErrInvalidTemplateData
		}
		pub, err := CanonicalEVMSecp256k1PublicKey(c.NewGroupPubkey)
		if err != nil || len(c.NewGroupPubkey) != 32 || !bytes.Equal(pub, c.NewGroupPubkey) {
			return nil, nil, nil, ErrInvalidPublicKey
		}
		if len(guardianPubkey) > 0 && bytes.Equal(pub, guardianPubkey) {
			return nil, nil, nil, ErrInvalidPublicKey
		}
		cutoff, err := ParseBatchSeq(c.FrozenNextBatchSeq)
		if err != nil {
			return nil, nil, nil, err
		}
		op, err := parseEVMSchnorrSignature(c.Signature)
		if err != nil {
			return nil, nil, nil, err
		}
		g, err := parseEVMSchnorrSignature(c.GuardianSignature)
		if err != nil {
			return nil, nil, nil, err
		}
		encoded = append(encoded, abiUintWord(new(big.Int).SetUint64(c.FromEpoch))...)
		encoded = append(encoded, abiUintWord(new(big.Int).SetUint64(c.ToEpoch))...)
		encoded = append(encoded, pub...)
		encoded = append(encoded, abiUintWord(cutoff)...)
		encoded = append(encoded, abiUintWord(op.E)...)
		encoded = append(encoded, abiUintWord(op.S)...)
		encoded = append(encoded, abiUintWord(g.E)...)
		encoded = append(encoded, abiUintWord(g.S)...)
		opSigs = append(opSigs, append([]byte(nil), c.Signature...))
		guardSigs = append(guardSigs, append([]byte(nil), c.GuardianSignature...))
	}
	return encoded, opSigs, guardSigs, nil
}

func decodeHandoverCertificateWordsV4(words []byte, count int) ([]SignedHandover, error) {
	if len(words) != count*handoverCertV4ByteSize {
		return nil, fmt.Errorf("invalid V4 handover certificates length")
	}
	certs := make([]SignedHandover, count)
	for i := range certs {
		b := words[i*handoverCertV4ByteSize : (i+1)*handoverCertV4ByteSize]
		from, to := new(big.Int).SetBytes(b[:32]), new(big.Int).SetBytes(b[32:64])
		if !from.IsUint64() || !to.IsUint64() || from.Sign() == 0 || from.Uint64() == ^uint64(0) || to.Uint64() != from.Uint64()+1 || (i > 0 && certs[i-1].ToEpoch != from.Uint64()) {
			return nil, fmt.Errorf("invalid V4 handover epoch sequence")
		}
		pub, err := CanonicalEVMSecp256k1PublicKey(b[64:96])
		if err != nil || !bytes.Equal(pub, b[64:96]) {
			return nil, ErrInvalidPublicKey
		}
		cutoff := new(big.Int).SetBytes(b[96:128])
		if cutoff.Sign() <= 0 || cutoff.Cmp(maxUint256) >= 0 {
			return nil, ErrInvalidTemplateData
		}
		op := append([]byte(nil), b[128:192]...)
		g := append([]byte(nil), b[192:256]...)
		if _, err := parseEVMSchnorrSignature(op); err != nil {
			return nil, err
		}
		if _, err := parseEVMSchnorrSignature(g); err != nil {
			return nil, err
		}
		certs[i] = SignedHandover{
			FromEpoch:          from.Uint64(),
			ToEpoch:            to.Uint64(),
			NewGroupPubkey:     pub,
			FrozenNextBatchSeq: cutoff.String(),
			Signature:          op,
			GuardianSignature:  g,
		}
	}
	return certs, nil
}

func (a *EVMAdapter) packageSignedWithHandoversV4(t *EVMTemplate, data, withdrawalSignature, guardianSignature []byte, certs []SignedHandover) (*chain.SignedPackage, error) {
	op, err := parseEVMSchnorrSignature(withdrawalSignature)
	if err != nil {
		return nil, err
	}
	guardian, err := parseEVMSchnorrSignature(guardianSignature)
	if err != nil {
		return nil, err
	}
	batch, err := t.WithdrawMessage()
	if err != nil {
		return nil, err
	}
	encodedCerts, certOpSigs, certGuardSigs, err := encodeHandoverCertificatesV4(certs, t.GuardianPubkey)
	if err != nil {
		return nil, err
	}
	if len(certs) > 0 && certs[len(certs)-1].ToEpoch != t.KeyEpoch {
		return nil, ErrInvalidTemplateData
	}
	tuple := batch[32:]
	const headBytes = 6 * evmWordSize       
	raw := make([]byte, 0, 4+headBytes+len(tuple)+len(encodedCerts))
	raw = append(raw, WithdrawBatchWithHandoversV4MethodID()...)
	raw = append(raw, abiUintWord(big.NewInt(headBytes))...)
	raw = append(raw, abiUintWord(op.E)...)
	raw = append(raw, abiUintWord(op.S)...)
	raw = append(raw, abiUintWord(guardian.E)...)
	raw = append(raw, abiUintWord(guardian.S)...)
	raw = append(raw, abiUintWord(big.NewInt(int64(headBytes+len(tuple))))...)
	raw = append(raw, tuple...)
	raw = append(raw, encodedCerts...)

	signatures := make([][]byte, 0, 1+len(certOpSigs))
	signatures = append(signatures, append([]byte(nil), withdrawalSignature...))
	signatures = append(signatures, certOpSigs...)
	guardianSignatures := make([][]byte, 0, 1+len(certGuardSigs))
	guardianSignatures = append(guardianSignatures, append([]byte(nil), guardianSignature...))
	guardianSignatures = append(guardianSignatures, certGuardSigs...)
	return &chain.SignedPackage{
		TemplateHash:       t.TemplateHash(),
		TemplateData:       data,
		Signatures:         signatures,
		GuardianSignatures: guardianSignatures,
		RawTx:              raw,
	}, nil
}

                                                                                 
func DecodeSignedHandoversV4(raw []byte) ([]SignedHandover, []byte, []byte, error) {
	bad := func() ([]SignedHandover, []byte, []byte, error) {
		return nil, nil, nil, fmt.Errorf("invalid V4 dual-authority handover calldata")
	}
	const headBytes = 6 * evmWordSize       
	if len(raw) < 4+headBytes+evmWordSize || !bytes.Equal(raw[:4], WithdrawBatchWithHandoversV4MethodID()) {
		return bad()
	}
	words := raw[4:]
	offset := new(big.Int).SetBytes(words[160:192])
	if new(big.Int).SetBytes(words[:32]).Cmp(big.NewInt(headBytes)) != 0 ||
		!offset.IsInt64() || offset.Int64() < headBytes || offset.Int64() > int64(len(words)-evmWordSize) || offset.Int64()%evmWordSize != 0 {
		return bad()
	}
	pos := int(offset.Int64())
	n := new(big.Int).SetBytes(words[pos : pos+evmWordSize])
	if !n.IsUint64() || n.Uint64() > MaxHandoversPerCall || len(words) != pos+evmWordSize+int(n.Uint64())*handoverCertV4ByteSize {
		return bad()
	}
	sig := append([]byte(nil), words[32:96]...)
	guardian := append([]byte(nil), words[96:160]...)
	if _, err := parseEVMSchnorrSignature(sig); err != nil {
		return bad()
	}
	if _, err := parseEVMSchnorrSignature(guardian); err != nil {
		return bad()
	}
	certs, err := decodeHandoverCertificateWordsV4(words[pos+evmWordSize:], int(n.Uint64()))
	if err != nil {
		return bad()
	}
	return certs, sig, guardian, nil
}

                                                                                             
func EncodeCatchUpAuthorityV4Call(certs []SignedHandover) ([]byte, error) {
	if len(certs) == 0 || len(certs) > MaxHandoversPerCall {
		return nil, ErrInvalidTemplateData
	}
	encodedCerts, _, _, err := encodeHandoverCertificatesV4(certs, nil)
	if err != nil {
		return nil, err
	}
	raw := make([]byte, 0, 4+evmWordSize+len(encodedCerts))
	raw = append(raw, CatchUpAuthorityV4MethodID()...)
	raw = append(raw, abiUintWord(big.NewInt(evmWordSize))...)
	raw = append(raw, encodedCerts...)
	return raw, nil
}

                                                                            
func DecodeCatchUpAuthorityV4Call(raw []byte) ([]SignedHandover, error) {
	if len(raw) < 4+2*evmWordSize || !bytes.Equal(raw[:4], CatchUpAuthorityV4MethodID()) {
		return nil, fmt.Errorf("invalid V4 catchUpAuthority calldata")
	}
	words := raw[4:]
	if new(big.Int).SetBytes(words[:32]).Cmp(big.NewInt(evmWordSize)) != 0 {
		return nil, fmt.Errorf("invalid V4 catchUpAuthority offset")
	}
	n := new(big.Int).SetBytes(words[32:64])
	if !n.IsUint64() || n.Uint64() == 0 || n.Uint64() > MaxHandoversPerCall || len(words) != 64+int(n.Uint64())*handoverCertV4ByteSize {
		return nil, fmt.Errorf("invalid V4 catchUpAuthority count")
	}
	return decodeHandoverCertificateWordsV4(words[64:], int(n.Uint64()))
}

func isAllowedLegacySweepSelector(sel []byte) bool {
	return len(sel) >= 4 && (bytes.Equal(sel[:4], defaultEVMMethodID()) || bytes.Equal(sel[:4], WithdrawBatchWithHandoversMethodID()))
}

                                                                                                           
                                                                                                                                      
                                                                                                 
func EncodeReceiveSweepFromLegacyVaultCall(legacyWithdrawCalldata []byte, rewardTokens []string) ([]byte, error) {
	if !isAllowedLegacySweepSelector(legacyWithdrawCalldata) {
		return nil, ErrInvalidTemplateData
	}
	if len(rewardTokens) == 0 || len(rewardTokens) > MaxWithdrawalsPerBatch {
		return nil, ErrInvalidOutput
	}
	tokenWords := make([]byte, 0, len(rewardTokens)*evmWordSize)
	var prev []byte
	for _, rawToken := range rewardTokens {
		canonical, tokenBytes, err := canonicalAddressBytes(rawToken)
		if err != nil || (prev != nil && bytes.Compare(prev, tokenBytes) >= 0) {
			return nil, ErrInvalidAddress
		}
		prev = append(prev[:0], tokenBytes...)
		word, _ := abiAddressWord(canonical)
		tokenWords = append(tokenWords, word...)
	}

	paddedLen := ((len(legacyWithdrawCalldata) + evmWordSize - 1) / evmWordSize) * evmWordSize
	const headBytes = 2 * evmWordSize      
	tokensOffset := headBytes + evmWordSize + paddedLen

	raw := make([]byte, 0, 4+tokensOffset+evmWordSize+len(tokenWords))
	raw = append(raw, ReceiveSweepFromLegacyVaultMethodID()...)
	raw = append(raw, abiUintWord(big.NewInt(headBytes))...)
	raw = append(raw, abiUintWord(big.NewInt(int64(tokensOffset)))...)
	raw = append(raw, abiUintWord(big.NewInt(int64(len(legacyWithdrawCalldata))))...)
	raw = append(raw, legacyWithdrawCalldata...)
	if pad := paddedLen - len(legacyWithdrawCalldata); pad > 0 {
		raw = append(raw, make([]byte, pad)...)
	}
	raw = append(raw, abiUintWord(big.NewInt(int64(len(rewardTokens))))...)
	raw = append(raw, tokenWords...)
	return raw, nil
}

                                                                                                
func DecodeReceiveSweepFromLegacyVaultCall(raw []byte) ([]byte, []string, error) {
	bad := func() ([]byte, []string, error) {
		return nil, nil, fmt.Errorf("invalid receiveSweepFromLegacyVault calldata")
	}
	const headBytes = 2 * evmWordSize
	if len(raw) < 4+headBytes+2*evmWordSize || !bytes.Equal(raw[:4], ReceiveSweepFromLegacyVaultMethodID()) {
		return bad()
	}
	words := raw[4:]
	offBytes := new(big.Int).SetBytes(words[:32])
	offTokens := new(big.Int).SetBytes(words[32:64])
	if offBytes.Cmp(big.NewInt(headBytes)) != 0 || !offTokens.IsInt64() {
		return bad()
	}
	bytesLenBig := new(big.Int).SetBytes(words[headBytes : headBytes+evmWordSize])
	if !bytesLenBig.IsInt64() || bytesLenBig.Int64() < 4 {
		return bad()
	}
	bytesLen := int(bytesLenBig.Int64())
	paddedLen := ((bytesLen + evmWordSize - 1) / evmWordSize) * evmWordSize
	expectedTokensOff := headBytes + evmWordSize + paddedLen
	if offTokens.Int64() != int64(expectedTokensOff) || len(words) < expectedTokensOff+evmWordSize {
		return bad()
	}
	                                                                
	dataStart := headBytes + evmWordSize
	for _, b := range words[dataStart+bytesLen : dataStart+paddedLen] {
		if b != 0 {
			return bad()
		}
	}
	legacyData := append([]byte(nil), words[dataStart:dataStart+bytesLen]...)
	if !isAllowedLegacySweepSelector(legacyData) {
		return bad()
	}
	tokCountBig := new(big.Int).SetBytes(words[expectedTokensOff : expectedTokensOff+evmWordSize])
	if !tokCountBig.IsInt64() || tokCountBig.Int64() <= 0 || tokCountBig.Int64() > MaxWithdrawalsPerBatch {
		return bad()
	}
	tokCount := int(tokCountBig.Int64())
	if len(words) != expectedTokensOff+evmWordSize+tokCount*evmWordSize {
		return bad()
	}
	tokens := make([]string, tokCount)
	var prev []byte
	for i := 0; i < tokCount; i++ {
		w := words[expectedTokensOff+evmWordSize+i*evmWordSize : expectedTokensOff+evmWordSize+(i+1)*evmWordSize]
		for _, b := range w[:12] {
			if b != 0 {
				return bad()
			}
		}
		addrBytes := w[12:32]
		if prev != nil && bytes.Compare(prev, addrBytes) >= 0 {
			return bad()
		}
		prev = append(prev[:0], addrBytes...)
		tokens[i] = checksumAddress(addrBytes)
	}
	return legacyData, tokens, nil
}
