package main

import (
	"context"
	"crypto/sha256"
	"dex/assetid"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"google.golang.org/protobuf/proto"
)

                                                                                 
                                                                                     
type localAssetIssue struct {
	Issuer string `json:"issuer"`
	Nonce  uint64 `json:"nonce"`
	ID     string `json:"token_id"`
}

func localAssetIssueTx(issuer string, nonce uint64, pub []byte) *pb.AnyTx {
	tx := generateIssueTokenTx(issuer, "Local demo asset", "DEMO", "100", true, nonce)
	tx.GetIssueTokenTx().CanFreeze = true
	tx.GetIssueTokenTx().CanBurn = true
	tx.GetBase().PublicKeys = &pb.PublicKeys{Keys: map[int32][]byte{int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): pub}}
	return tx
}

func loadLocalAssetIssue(path, issuer string, pub []byte) (localAssetIssue, error) {
	var issue localAssetIssue
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return issue, nil
	}
	if err != nil {
		return issue, err
	}
	if err := json.Unmarshal(data, &issue); err != nil {
		return issue, err
	}
	if issue.Issuer != issuer || issue.ID != localAssetIssueTx(issuer, issue.Nonce, pub).GenerateTxID() {
		return issue, fmt.Errorf("unexpected issue intent at %s", path)
	}
	return issue, nil
}

func (issue localAssetIssue) save(path string) error {
	return writeLocalScenarioJSON(path, issue)
}

                                                                             
                                                         
func localAssetFreezeTarget(issuer string) string {
	digest := sha256.Sum256([]byte("local-devnet demo freeze target/" + issuer))
	return "0x" + hex.EncodeToString(digest[12:])
}

func localAssetAction(token *pb.Token, base *pb.BaseMessage, issuer, partner, target string, frozen bool) *pb.AnyTx {
	if token.Owner != base.FromAddress || !token.CanMint || !token.CanBurn || !token.CanFreeze {
		return nil
	}
	id := token.Address
	switch {
	case token.Owner == issuer && token.TotalSupply == "100" && !frozen:
		return &pb.AnyTx{Content: &pb.AnyTx_MintTokenTx{MintTokenTx: &pb.MintTokenTx{Base: base, TokenAddr: id, Amount: "1", To: partner}}}
	case token.Owner == issuer && token.TotalSupply == "101" && !frozen:
		return &pb.AnyTx{Content: &pb.AnyTx_FreezeTx{FreezeTx: &pb.FreezeTx{Base: base, TokenAddr: id, TargetAddr: target, Freeze: true}}}
	case token.Owner == issuer && token.TotalSupply == "101" && frozen:
		return &pb.AnyTx{Content: &pb.AnyTx_TransferOwnershipTx{TransferOwnershipTx: &pb.TransferOwnershipTx{Base: base, TokenAddr: id, NewOwner: partner}}}
	case token.Owner == partner && token.TotalSupply == "101" && frozen:
		return &pb.AnyTx{Content: &pb.AnyTx_FreezeTx{FreezeTx: &pb.FreezeTx{Base: base, TokenAddr: id, TargetAddr: target}}}
	case token.Owner == partner && token.TotalSupply == "101" && !frozen:
		return &pb.AnyTx{Content: &pb.AnyTx_BurnTokenTx{BurnTokenTx: &pb.BurnTokenTx{Base: base, TokenAddr: id, Amount: "1"}}}
	case token.Owner == partner && token.TotalSupply == "100" && !frozen:
		return &pb.AnyTx{Content: &pb.AnyTx_TransferOwnershipTx{TransferOwnershipTx: &pb.TransferOwnershipTx{Base: base, TokenAddr: id, NewOwner: issuer}}}
	}
	return nil
}

func (s *TxSimulator) runLocalAssetScenario(ctx context.Context, node *NodeInstance, addresses []string) {
	if len(addresses) < 2 || node == nil || node.DBManager == nil || (node.Address != addresses[0] && node.Address != addresses[1]) {
		return
	}
	issuer, partner := addresses[0], addresses[1]
	path := os.Getenv("DEX_LOCAL_SIM_ASSET_FILE")
	if path == "" {
		logs.Warn("SIMULATOR: DEX_LOCAL_SIM_ASSET_FILE is required for the local demo asset")
		return
	}
	target := localAssetFreezeTarget(issuer)
	accountKey, issuerKey := keys.KeyAccount(node.Address), keys.KeyAccount(issuer)
	refKey, partnerRef := keys.KeyReferrer(issuer), keys.KeyReferrer(partner)
	fbKey := keys.KeyBalance(node.Address, assetid.FB)
	basicKeys := []string{accountKey}
	if node.Address == issuer {
		basicKeys = append(basicKeys, refKey, partnerRef, fbKey)
	} else {
		basicKeys = append(basicKeys, issuerKey)
	}
	var lastHeight, waitForNonce uint64
	                                                                              
	                                                                             
	for _, tx := range node.TxPool.PendingAccountTxs(node.Address) {
		waitForNonce = max(waitForNonce, tx.GetBase().Nonce+1)
	}
	var issue localAssetIssue
	confirmed := false
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if s.paused.Load() || !isActiveSimNode(node) {
			continue
		}
		_, height := node.ConsensusManager.GetLastAccepted()
		if height <= lastHeight {
			continue
		}
		lastHeight = height
		snapshotKeys := basicKeys
		if issue.ID != "" {
			snapshotKeys = append(snapshotKeys, keys.KeyToken(issue.ID), keys.KeyFreeze(target, issue.ID))
		}
		state, err := node.DBManager.GetKVs(snapshotKeys)
		if err != nil {
			continue
		}
		var account pb.Account
		if proto.Unmarshal(state[accountKey], &account) != nil || account.Address != node.Address || account.Nonce < waitForNonce {
			continue
		}
		if !confirmed {
			var owner pb.Account
			if proto.Unmarshal(state[issuerKey], &owner) != nil {
				continue
			}
			pub := owner.GetPublicKeys().GetKeys()[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)]
			if len(pub) == 0 {
				continue
			}
			saved, err := loadLocalAssetIssue(path, issuer, pub)
			if err != nil {
				logs.Warn("SIMULATOR: local asset issuance: %v", err)
				return
			}
			if saved != issue {
				issue = saved
				continue
			}                                           
			if len(state[keys.KeyToken(issue.ID)]) == 0 {
				if node.Address != issuer {
					continue
				}
				nonce, _, ok := s.submitGeneratedTx(node, func(n uint64) *pb.AnyTx {
					if issue.ID != "" && n != issue.Nonce && account.Nonce <= issue.Nonce {
						return nil
					}
					tx := localAssetIssueTx(issuer, n, pub)
					intent := localAssetIssue{Issuer: issuer, Nonce: n, ID: tx.GenerateTxID()}
					if intent != issue {
						if err := intent.save(path); err != nil {
							logs.Warn("SIMULATOR: save local asset issuance: %v", err)
							return nil
						}
						issue = intent
					}
					return tx
				})
				if ok {
					waitForNonce = nonce + 1
				}
				continue
			}
			confirmed = true
		}
		var token pb.Token
		if proto.Unmarshal(state[keys.KeyToken(issue.ID)], &token) != nil || token.Address != issue.ID {
			continue
		}
		frozen := string(state[keys.KeyFreeze(target, issue.ID)]) == "true"
		base := &pb.BaseMessage{FromAddress: node.Address, Fee: "1000", Status: pb.Status_PENDING}
		var tx *pb.AnyTx
		var fb pb.TokenBalanceRecord
		switch {
		case node.Address == issuer && len(state[refKey]) == 0 && len(state[partnerRef]) == 0:
			tx = &pb.AnyTx{Content: &pb.AnyTx_SetReferrerTx{SetReferrerTx: &pb.SetReferrerTx{Base: base, ReferrerAddress: partner}}}
		case node.Address == issuer && height%8 == 1 && account.IsMiner && account.RewardAddress != "" && account.Ip != "" && proto.Unmarshal(state[fbKey], &fb) == nil && fb.GetBalance().GetMinerLockedBalance() == strconv.FormatUint(protocol.MinMinerStakeRaw, 10):
			tx = generateMinerTx(node.Address, pb.OrderOp_ADD, "1", 0)
		default:
			tx = localAssetAction(&token, base, issuer, partner, target, frozen)
		}
		if tx == nil {
			continue
		}
		nonce, _, ok := s.submitGeneratedTx(node, func(n uint64) *pb.AnyTx { tx.GetBase().Nonce = n; return tx })
		if ok {
			waitForNonce = nonce + 1
		}
	}
}
