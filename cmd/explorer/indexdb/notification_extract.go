package indexdb

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"

	"dex/assetid"
	"dex/keys"
	"dex/pb"
	"dex/queryevents"
)

var canonicalActivityOwner = regexp.MustCompile(`^(.+?)_[0-9]{20}_.+$`)

func activityEvent(key string, raw []byte) (queryevents.Event, bool) {
	rest := strings.TrimPrefix(key, keys.KeyUserActivityFamilyPrefix())
	match := canonicalActivityOwner.FindStringSubmatch(rest)
	var event queryevents.Event
	if len(match) != 2 || json.Unmarshal(raw, &event) != nil || event.Kind == "" {
		return event, false
	}
	event.Owner = match[1]
	return event, true
}

func extractNotifications(block *pb.Block, model *pb.BlockReadModel) ([]Notification, error) {
	events := make([]Notification, 0, len(block.Body)*2)
	add := func(source string, event queryevents.Event) {
		if event.Owner == "" {
			return
		}
		event.Height = block.Header.Height
		sum := sha256.Sum256([]byte(block.BlockHash + "\x00" + source + "\x00" + strings.ToLower(event.Owner) + "\x00" + event.Kind))
		events = append(events, Notification{Key: hex.EncodeToString(sum[:]), Record: event})
	}
	receipts := make(map[string]queryevents.Receipt, len(block.Body))
	rentPayments := make(map[string]*big.Int)
	for _, mutation := range model.GetMutations() {
		if mutation.Op != pb.ReadModelMutationOp_READ_MODEL_MUTATION_PUT {
			continue
		}
		switch {
		case strings.HasPrefix(mutation.Key, queryevents.ReceiptPrefix):
			var r queryevents.Receipt
			if err := json.Unmarshal(mutation.Value, &r); err != nil {
				return nil, err
			}
			receipts[r.TxID] = r
		case strings.HasPrefix(mutation.Key, queryevents.StateEventPrefix):
			var e queryevents.Event
			if err := json.Unmarshal(mutation.Value, &e); err != nil {
				return nil, err
			}
			add(mutation.Key, e)
		case strings.HasPrefix(mutation.Key, keys.KeyUserActivityFamilyPrefix()):
			if e, ok := activityEvent(mutation.Key, mutation.Value); ok {
				if e.Kind == "RENT_PAID" {
					amount, ok := new(big.Int).SetString(e.Amount, 10)
					if !ok {
						return nil, fmt.Errorf("invalid settled rent fact")
					}
					if rentPayments[e.Owner] == nil {
						rentPayments[e.Owner] = new(big.Int)
					}
					rentPayments[e.Owner].Add(rentPayments[e.Owner], amount)
				} else {
					add(mutation.Key, e)
				}
			}
		}
	}
	owners := make([]string, 0, len(rentPayments))
	for owner := range rentPayments {
		owners = append(owners, owner)
	}
	sort.Strings(owners)
	for _, owner := range owners {
		add("settled_rent", queryevents.Event{Owner: owner, Kind: "RENT_PAID", Token: assetid.FB, Amount: rentPayments[owner].String()})
	}
	for i, tx := range block.Body {
		if tx == nil || tx.GetBase() == nil {
			continue
		}
		base := tx.GetBase()
		r, hasReceipt := receipts[base.TxId]
		status := base.Status.String()
		if hasReceipt {
			status = r.Status
		}
		source := fmt.Sprintf("transaction/%020d/%s", i, base.TxId)
		emit := func(owner, kind, token, amount, ref, note string) {
			add(source, queryevents.Event{Owner: owner, Kind: kind, TxID: base.TxId, Token: token, Amount: amount, Ref: ref, Note: note})
		}
		                                                                      
		if hasReceipt {
			if fee, ok := new(big.Int).SetString(r.Fee, 10); ok && fee.Sign() > 0 {
				emit(base.FromAddress, "FEE_PAID", assetid.FB, fee.String(), base.TxId, "")
			}
		}
		if status == "FAILED" {
			                                                                           
			                                              
			note := r.Error
			if note == "" {
				note = base.StatusText
			}
			if len(note) > 2048 {
				note = note[:2048]
			}
			emit(base.FromAddress, "TX_FAILED", "", "", base.TxId, note)
			continue
		}
		if status != "SUCCEED" {
			continue
		}
		switch c := tx.Content.(type) {
		case *pb.AnyTx_Transaction:
			t := c.Transaction
			if strings.EqualFold(base.FromAddress, t.To) {
				emit(t.To, "TRANSFER_SELF", t.TokenAddress, t.Amount, base.TxId, t.To)
			} else {
				emit(base.FromAddress, "TRANSFER_OUT", t.TokenAddress, t.Amount, base.TxId, t.To)
				emit(t.To, "TRANSFER_IN", t.TokenAddress, t.Amount, base.TxId, base.FromAddress)
			}
		case *pb.AnyTx_IssueTokenTx:
			emit(base.FromAddress, "TOKEN_ISSUED", base.TxId, c.IssueTokenTx.TotalSupply, base.TxId, "")
		case *pb.AnyTx_MintTokenTx:
			t := c.MintTokenTx
			to := t.To
			if to == "" {
				to = base.FromAddress
			}
			emit(base.FromAddress, "TOKEN_MINTED", t.TokenAddr, t.Amount, to, "")
			if !strings.EqualFold(to, base.FromAddress) {
				emit(to, "TOKEN_MINT_RECEIVED", t.TokenAddr, t.Amount, base.FromAddress, "")
			}
		case *pb.AnyTx_BurnTokenTx:
			t := c.BurnTokenTx
			emit(base.FromAddress, "TOKEN_BURNED", t.TokenAddr, t.Amount, base.TxId, "")
		case *pb.AnyTx_FreezeTx:
			t := c.FreezeTx
			kind := "TOKEN_UNFROZEN"
			if t.Freeze {
				kind = "TOKEN_FROZEN"
			}
			emit(base.FromAddress, kind, t.TokenAddr, "", t.TargetAddr, "")
			if !strings.EqualFold(t.TargetAddr, base.FromAddress) {
				emit(t.TargetAddr, kind, t.TokenAddr, "", base.FromAddress, "")
			}
		case *pb.AnyTx_TransferOwnershipTx:
			t := c.TransferOwnershipTx
			emit(base.FromAddress, "TOKEN_OWNER_CHANGED", t.TokenAddr, "", t.NewOwner, "")
			if t.NewOwner != "" && t.NewOwner != "0x0" && !strings.EqualFold(t.NewOwner, base.FromAddress) {
				emit(t.NewOwner, "TOKEN_OWNER_CHANGED", t.TokenAddr, "", base.FromAddress, "")
			}
		case *pb.AnyTx_MinerTx:
			t := c.MinerTx
			kind := "MINER_STAKE"
			if t.Op == pb.OrderOp_REMOVE {
				kind = "MINER_EXIT_REQUESTED"
			}
			emit(base.FromAddress, kind, assetid.FB, t.Amount, t.RewardAddress, "")
		case *pb.AnyTx_WitnessStakeTx:
			if c.WitnessStakeTx.Op == pb.OrderOp_REMOVE {
				emit(base.FromAddress, "WITNESS_EXIT_REQUESTED", assetid.FB, c.WitnessStakeTx.Amount, base.TxId, "")
			}
		case *pb.AnyTx_SetReferrerTx:
			emit(base.FromAddress, "INVITER_BOUND", "", "", c.SetReferrerTx.ReferrerAddress, "")
		}
	}
	return events, nil
}
