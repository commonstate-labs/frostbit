package vm

import (
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"fmt"
	"net"
	"strconv"
	"strings"
)

                                                                                                     
                                                                                                       
type MinerInfoTxHandler struct{}

const maxEndpointLen = 253 + 6                               

func (h *MinerInfoTxHandler) Kind() string            { return "miner_info" }
func (h *MinerInfoTxHandler) Apply(_ *pb.AnyTx) error { return ErrNotImplemented }

func (h *MinerInfoTxHandler) DryRun(tx *pb.AnyTx, sv StateView) ([]WriteOp, *Receipt, error) {
	mtx := tx.GetMinerInfoTx()
	if mtx == nil || mtx.Base == nil {
		return nil, nil, fmt.Errorf("not a MinerInfoTx")
	}
	base := mtx.Base
	snap := sv.Snapshot()
	fail := func(msg string) ([]WriteOp, *Receipt, error) {
		_ = sv.Revert(snap)
		return nil, &Receipt{TxID: base.TxId, Status: "FAILED", Error: msg}, fmt.Errorf("%s", msg)
	}

	chainID, height, err := resolveMinerTxContext(sv, base)
	if err != nil {
		return fail(err.Error())
	}
	hasPK := len(mtx.Bls12381PublicKey) > 0
	hasProof := len(mtx.Bls12381Proof) > 0
	if hasPK || hasProof {
		if !protocol.BLS12381PhaseAActive(chainID, height) {
			return fail(fmt.Sprintf("BLS12-381 key binding is not active at height %d", height))
		}
		if hasPK != hasProof {
			return fail("bls12381_public_key and bls12381_proof must be provided together")
		}
	}

	accountKey := keys.KeyAccount(base.FromAddress)
	data, exists, err := sv.Get(accountKey)
	if err != nil || !exists {
		return fail("miner account not found")
	}
	var account pb.Account
	if err := unmarshalProtoCompat(data, &account); err != nil {
		return fail("failed to parse miner account")
	}

	endpoint := strings.TrimSpace(mtx.Endpoint)
	nextEndpoint := account.Ip
	if hasPK {
		                                                                                     
		if endpoint != "" {
			if err := validateMinerEndpoint(endpoint); err != nil {
				return fail(err.Error())
			}
			nextEndpoint = endpoint
		}
	} else {
		if endpoint == "" {
			if account.IsMiner {
				return fail("active or probation miner endpoint cannot be cleared; exit mining first")
			}
		} else if err := validateMinerEndpoint(endpoint); err != nil {
			return fail(err.Error())
		}
		nextEndpoint = endpoint
	}
	endpointChanged := account.Ip != nextEndpoint

	var (
		accountChanged bool
		ownerOp        *WriteOp
	)
	if hasPK {
		secpKey, err := canonicalMinerSecpKey(base)
		if err != nil {
			return fail(err.Error())
		}
		bls12381Key, err := canonicalMinerBLS12381Key(mtx.Bls12381PublicKey)
		if err != nil {
			return fail(err.Error())
		}
		if err := verifyMinerBLS12381PoP(chainID, base.FromAddress, secpKey, bls12381Key, mtx.Bls12381Proof); err != nil {
			return fail(err.Error())
		}
		accountChanged, ownerOp, err = bindMinerBLS12381KeyWithOp(sv, &account, base.FromAddress, secpKey, bls12381Key)
		if err != nil {
			return fail(err.Error())
		}
	}

	if !endpointChanged && !accountChanged && ownerOp == nil {
		                                                                      
		return nil, &Receipt{TxID: base.TxId, Status: "SUCCEED", BlockHeight: base.ExecutedHeight}, nil
	}

	ws := make([]WriteOp, 0, 2)
	if ownerOp != nil {
		ws = append(ws, *ownerOp)
	}
	if endpointChanged || accountChanged {
		account.Ip = nextEndpoint
		out, err := MarshalProto(&account)
		if err != nil {
			return fail("failed to marshal account")
		}
		sv.Set(accountKey, out)
		ws = append(ws, WriteOp{Key: accountKey, Value: out, Category: "account"})
	}
	return ws, &Receipt{
		TxID: base.TxId, Status: "SUCCEED", BlockHeight: base.ExecutedHeight,
		WriteCount: len(ws),
		Logs:       []string{fmt.Sprintf("miner_info: %s → %q", base.FromAddress, nextEndpoint)},
	}, nil
}

                                                                                  
                                                                                 
func validateMinerEndpoint(ep string) error {
	if len(ep) > maxEndpointLen {
		return fmt.Errorf("endpoint too long (%d > %d)", len(ep), maxEndpointLen)
	}
	host, portStr, err := net.SplitHostPort(ep)
	if err != nil {
		return fmt.Errorf("endpoint must be host:port: %v", err)
	}
	if host == "" {
		return fmt.Errorf("endpoint host is empty")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("endpoint port invalid")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsUnspecified() {
			return fmt.Errorf("endpoint IP not routable")
		}
		return nil
	}
	if !isValidDomain(host) {
		return fmt.Errorf("endpoint host is not a valid IP or domain")
	}
	return nil
}

                                                                                                                  
                                                               
func isValidDomain(s string) bool {
	if len(s) == 0 || len(s) > 253 {
		return false
	}
	if strings.EqualFold(s, "localhost") {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
				(c >= '0' && c <= '9') || c == '-'
			if !ok {
				return false
			}
		}
	}
	return true
}
