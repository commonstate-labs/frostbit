package vm

import (
	"bytes"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"

	"dex/assetid"
	"dex/future"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/utils"

	"github.com/btcsuite/btcd/btcec/v2"
	"google.golang.org/protobuf/proto"
)

func loadSessionRecord(sv StateView, sessionID string) (*pb.SessionRecord, bool, error) {
	raw, exists, err := sv.Get(keys.KeySession(sessionID))
	if err != nil || !exists || len(raw) == 0 {
		return nil, false, err
	}
	var rec pb.SessionRecord
	if err := proto.Unmarshal(raw, &rec); err != nil {
		return nil, false, fmt.Errorf("decode session record %s: %w", sessionID, err)
	}
	return &rec, true, nil
}

func saveSessionRecord(sv StateView, rec *pb.SessionRecord) error {
	raw, err := proto.Marshal(rec)
	if err != nil {
		return err
	}
	sv.Set(keys.KeySession(rec.SessionId), raw)
	return nil
}

func validateSessionPublicKey(algo pb.SignAlgo, pub []byte) error {
	switch algo {
	case pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX:
		parsed, err := btcec.ParsePubKey(pub)
		if err != nil || !bytes.Equal(pub, parsed.SerializeCompressed()) {
			return fmt.Errorf("session secp256k1 public key must be 33-byte compressed canonical encoding")
		}
		return nil
	case pb.SignAlgo_SIGN_ALGO_ML_DSA_65:
		if len(pub) != protocol.MLDSA65PublicKeySize {
			return fmt.Errorf("session ML-DSA-65 public key must be %d bytes", protocol.MLDSA65PublicKeySize)
		}
		return nil
	default:
		return fmt.Errorf("unsupported session signing algorithm %v", algo)
	}
}

func canonicalizeSessionPairs(in []string) ([]string, error) {
	if len(in) == 0 || len(in) > protocol.MaxSessionAllowedPairs {
		return nil, fmt.Errorf("allowed_pairs must have 1..%d entries", protocol.MaxSessionAllowedPairs)
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, p := range in {
		if !protocol.IsValidSessionPair(p) {
			return nil, fmt.Errorf("invalid session allowed pair %q", p)
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	sort.Strings(out)
	return out, nil
}

func sessionPairAllowed(allowed []string, pair string) bool {
	idx := sort.SearchStrings(allowed, pair)
	return idx < len(allowed) && allowed[idx] == pair
}

func moveSessionFunds(sv StateView, from, to string, items []*pb.SessionTokenAmount, height uint64, txID, reason string) error {
	if len(items) > protocol.MaxSessionFundsPerTx {
		return fmt.Errorf("too many fund entries: %d > %d", len(items), protocol.MaxSessionFundsPerTx)
	}
	seen := make(map[string]struct{}, len(items))
	ledger := NewLedger(sv)
	for _, item := range items {
		if item == nil || !assetid.Valid(item.Token) {
			return fmt.Errorf("invalid fund token asset ID")
		}
		if _, dup := seen[item.Token]; dup {
			return fmt.Errorf("duplicate fund token %s", item.Token)
		}
		seen[item.Token] = struct{}{}
		amt, err := parsePositiveBalanceStrict("session fund amount", item.Amount)
		if err != nil {
			return err
		}
		if IsFrozen(sv, from, item.Token) || IsFrozen(sv, to, item.Token) {
			return fmt.Errorf("account is frozen for token %s", item.Token)
		}
		if err := ledger.Move(MoveRequest{
			Account: from, Token: item.Token, Amount: amt,
			From: BucketAvailable, To: BucketExternal,
			Reason: reason + "_out", Height: height, TxID: txID,
		}); err != nil {
			return fmt.Errorf("insufficient %s balance: %w", item.Token, err)
		}
		if err := ledger.Move(MoveRequest{
			Account: to, Token: item.Token, Amount: amt,
			From: BucketExternal, To: BucketAvailable,
			Reason: reason + "_in", Height: height, TxID: txID,
		}); err != nil {
			return err
		}
	}
	return nil
}

                                                                                                    
                                                                                                                                                               
func preAuthSessionTx(sv StateView, tx *pb.AnyTx, height uint64) (*pb.SessionRecord, error) {
	base := tx.GetBase()
	if base == nil {
		return nil, fmt.Errorf("missing base message")
	}
	chainID := networkChainIDFromView(sv)
	if !protocol.V11Active(chainID, height) {
		return nil, fmt.Errorf("v1.1 session key is not active at height %d", height)
	}
	sid, ok := protocol.SessionIDFromAddress(base.FromAddress)
	if !ok {
		return nil, fmt.Errorf("invalid session address")
	}
	rec, exists, err := loadSessionRecord(sv, sid)
	if err != nil {
		return nil, err
	}
	if !exists || rec == nil {
		return nil, fmt.Errorf("session not found")
	}
	if rec.Status != pb.SessionStatus_SESSION_STATUS_ACTIVE {
		return nil, fmt.Errorf("session is not active")
	}
	if height > rec.ExpiresAtHeight {
		return nil, fmt.Errorf("session expired at height %d", rec.ExpiresAtHeight)
	}
	if base.PublicKeys == nil || len(base.PublicKeys.Keys) != 1 {
		return nil, fmt.Errorf("session tx must carry exactly one signing public key")
	}
	pub := base.PublicKeys.Keys[int32(rec.SessionAlgo)]
	if len(pub) == 0 || !bytes.Equal(pub, rec.SessionPublicKey) {
		return nil, fmt.Errorf("session public key mismatch")
	}
	return rec, nil
}

                                                                                                                                 
                                                                                                                                                                         
func checkSessionPolicyGate(sv StateView, tx *pb.AnyTx, rec *pb.SessionRecord, height uint64) error {
	if rec == nil {
		return fmt.Errorf("missing session record")
	}
	kind := tx.GetKind()
	if !protocol.IsSessionAllowedTxKind(kind) {
		return fmt.Errorf("tx kind %q forbidden for session key", kind)
	}
	saddr := rec.SessionAddress
	switch c := tx.GetContent().(type) {
	case *pb.AnyTx_OrderTx:
		ord := c.OrderTx
		if ord == nil {
			return fmt.Errorf("missing order_tx")
		}
		if ord.Op == pb.OrderOp_ADD {
			pair := utils.GeneratePairKey(ord.BaseToken, ord.QuoteToken)
			if !sessionPairAllowed(rec.AllowedPairs, pair) {
				return fmt.Errorf("spot pair %s is not in session allowed_pairs", pair)
			}
			return nil
		}
		if ord.Op == pb.OrderOp_REMOVE {
			raw, exists, err := sv.Get(keys.KeyOrderState(ord.OpTargetId))
			if err != nil || !exists {
				return fmt.Errorf("target spot order not found")
			}
			var st pb.OrderState
			if err := unmarshalProtoCompat(raw, &st); err != nil || st.Owner != saddr {
				return fmt.Errorf("session cannot cancel another account's spot order")
			}
			return nil
		}
		return fmt.Errorf("unsupported order op")

	case *pb.AnyTx_FutureOrderTx:
		ftx := c.FutureOrderTx
		if ftx == nil {
			return fmt.Errorf("missing future_order_tx")
		}
		if !sessionPairAllowed(rec.AllowedPairs, ftx.Pair) {
			return fmt.Errorf("perpetual pair %s is not in session allowed_pairs", ftx.Pair)
		}
		if !ftx.IsClose {
			if rec.MaxLeverage == 0 {
				return fmt.Errorf("session is spot-only (max_leverage=0)")
			}
			if ftx.Leverage == 0 || ftx.Leverage > rec.MaxLeverage {
				return fmt.Errorf("leverage %d exceeds session max_leverage %d", ftx.Leverage, rec.MaxLeverage)
			}
		} else if ftx.ClosePositionId != "" {
			pos, err := (&svPositionStore{sv: sv}).GetPosition(ftx.ClosePositionId)
			if err != nil || pos == nil || pos.Owner != saddr || pos.Pair != ftx.Pair {
				return fmt.Errorf("session close target position mismatch")
			}
		} else {
			side := future.Side(ftx.Side)
			if side != future.Long && side != future.Short {
				return fmt.Errorf("invalid session close side: %d", ftx.Side)
			}
			cnt, cntErr := (&svPositionStore{sv: sv}).GetOpenPositionCount(saddr, ftx.Pair, side.Opposite())
			if cntErr != nil || cnt == 0 {
				return fmt.Errorf("session has no open opposite position to close")
			}
		}
		return nil

	case *pb.AnyTx_FutureOrderCancelTx:
		ftx := c.FutureOrderCancelTx
		if ftx == nil || ftx.OrderId == "" {
			return fmt.Errorf("missing future order_id")
		}
		raw, exists, err := sv.Get(keys.KeyFutureOrderState(ftx.OrderId))
		if err != nil || !exists {
			return fmt.Errorf("future order not found")
		}
		var st pb.FutureOrderState
		if err := proto.Unmarshal(raw, &st); err != nil || futureOrderOwner(&st) != saddr {
			return fmt.Errorf("session cannot cancel another account's future order")
		}
		return nil

	case *pb.AnyTx_FutureAddMarginTx:
		ftx := c.FutureAddMarginTx
		if ftx == nil {
			return fmt.Errorf("missing future_add_margin_tx")
		}
		pos, err := (&svPositionStore{sv: sv}).GetPosition(ftx.PositionId)
		if err != nil || pos == nil || pos.Status != future.StatusOpen || pos.Owner != saddr {
			return fmt.Errorf("session add margin target position mismatch")
		}
		if !sessionPairAllowed(rec.AllowedPairs, pos.Pair) {
			return fmt.Errorf("position pair %s not allowed for session", pos.Pair)
		}
		return nil

	case *pb.AnyTx_FutureRemoveMarginTx:
		                                                                                                                 
		ftx := c.FutureRemoveMarginTx
		if ftx == nil {
			return fmt.Errorf("missing future_remove_margin_tx")
		}
		if rec.MaxLeverage == 0 {
			return fmt.Errorf("session is spot-only (max_leverage=0)")
		}
		amt, ok := new(big.Int).SetString(ftx.Amount, 10)
		if !ok || amt.Sign() <= 0 {
			return fmt.Errorf("invalid remove margin amount")
		}
		pos, err := (&svPositionStore{sv: sv}).GetPosition(ftx.PositionId)
		if err != nil || pos == nil || pos.Status != future.StatusOpen || pos.Owner != saddr {
			return fmt.Errorf("session remove margin target position mismatch")
		}
		if !sessionPairAllowed(rec.AllowedPairs, pos.Pair) {
			return fmt.Errorf("position pair %s not allowed for session", pos.Pair)
		}
		effMargin := pos.Margin
		if pending, pErr := newFutureEngine(sv, height).PreviewPendingFundingStrict(pos); pErr != nil {
			return fmt.Errorf("preview pending funding: %w", pErr)
		} else if pending != nil && pending.Sign() < 0 {
			var subErr error
			if effMargin, subErr = SafeSub(effMargin, new(big.Int).Neg(pending)); subErr != nil {
				return fmt.Errorf("remove margin would result in non-positive margin")
			}
		}
		newMargin, subErr := SafeSub(effMargin, amt)
		if subErr != nil || newMargin.Sign() <= 0 {
			return fmt.Errorf("remove margin would result in non-positive margin")
		}
		maxLev := rec.MaxLeverage
		if cfg, cfgErr := loadFutureMarketConfig(sv, pos.Pair); cfgErr == nil && cfg != nil && cfg.MaxLeverage > 0 && cfg.MaxLeverage < maxLev {
			maxLev = cfg.MaxLeverage
		}
		refPrice := pos.EntryPrice
		if mp, mpErr := (&svMarkPriceProvider{sv: sv}).GetMarkPrice(pos.Pair); mpErr == nil && mp != nil && mp.Sign() > 0 && (refPrice == nil || mp.Cmp(refPrice) > 0) {
			refPrice = mp
		}
		if newMargin.Cmp(future.CalcRequiredMargin(pos.Quantity, refPrice, maxLev)) < 0 {
			return fmt.Errorf("remove margin would exceed session max_leverage %d", maxLev)
		}
		return nil

	default:
		return fmt.Errorf("tx kind %q forbidden for session key", kind)
	}
}

                                                                                                                                            
func canOwnerTakeoverClosingSession(sv StateView, caller, posOwner string) (string, bool, error) {
	sid, ok := protocol.SessionIDFromAddress(posOwner)
	if !ok {
		return "", false, nil
	}
	rec, exists, err := loadSessionRecord(sv, sid)
	if err != nil || !exists || rec == nil {
		return "", false, err
	}
	if rec.Owner == caller && rec.Status == pb.SessionStatus_SESSION_STATUS_CLOSING {
		return sid, true, nil
	}
	return "", false, nil
}

                                                                                

type SessionCreateTxHandler struct{}

func (h *SessionCreateTxHandler) Kind() string            { return "session_create" }
func (h *SessionCreateTxHandler) Apply(_ *pb.AnyTx) error { return ErrNotImplemented }

func (h *SessionCreateTxHandler) DryRun(tx *pb.AnyTx, sv StateView) ([]WriteOp, *Receipt, error) {
	wrap, ok := tx.GetContent().(*pb.AnyTx_SessionCreateTx)
	if !ok || wrap.SessionCreateTx == nil || wrap.SessionCreateTx.Base == nil {
		return nil, failedReceipt(tx.GetBase(), "invalid session_create tx"), errors.New("invalid session_create tx")
	}
	stx := wrap.SessionCreateTx
	base := stx.Base
	height := base.ExecutedHeight
	chainID := networkChainIDFromView(sv)
	if !protocol.V11Active(chainID, height) {
		return nil, failedReceipt(base, "v1.1 session key not active"), errors.New("v1.1 session key not active")
	}
	if !protocol.IsCanonicalUserAddress(base.FromAddress, true) {
		return nil, failedReceipt(base, "session owner must be a canonical user address"), errors.New("session owner must be a canonical user address")
	}
	if err := validateSessionPublicKey(stx.SessionAlgo, stx.SessionPublicKey); err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	pairs, err := canonicalizeSessionPairs(stx.AllowedPairs)
	if err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	gp := EffectiveGovParamsAt(sv, height)
	if stx.MaxLeverage > gp.FutureDefaultMaxLeverage {
		err := fmt.Errorf("max_leverage %d exceeds protocol limit %d", stx.MaxLeverage, gp.FutureDefaultMaxLeverage)
		return nil, failedReceipt(base, err.Error()), err
	}
	maxTTL := protocol.MaxSessionTTLForChain(chainID)
	if stx.ExpiresAtHeight <= height || stx.ExpiresAtHeight-height > maxTTL {
		err := fmt.Errorf("expires_at_height must be in (%d, %d]", height, height+maxTTL)
		return nil, failedReceipt(base, err.Error()), err
	}

	                                                                          
	existingKVs, err := scanStateViewOrderedAfter(sv, keys.KeyOwnerSessionPrefix(base.FromAddress), "", protocol.MaxSessionsPerOwner+1, false)
	if err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	if len(existingKVs) >= protocol.MaxSessionsPerOwner {
		err := fmt.Errorf("owner has reached maximum %d sessions", protocol.MaxSessionsPerOwner)
		return nil, failedReceipt(base, err.Error()), err
	}

	sid := protocol.DeriveSessionID(chainID, base.FromAddress, base.Nonce, byte(stx.SessionAlgo), stx.SessionPublicKey)
	if _, exists, err := sv.Get(keys.KeySession(sid)); err != nil {
		return nil, failedReceipt(base, err.Error()), err
	} else if exists {
		err := fmt.Errorf("session already exists: %s", sid)
		return nil, failedReceipt(base, err.Error()), err
	}
	saddr := protocol.SessionAddressFromID(sid)

	                                                                                              
	accBytes, err := MarshalProto(&pb.Account{Address: saddr, Nonce: 0})
	if err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	sv.Set(keys.KeyAccount(saddr), accBytes)

	if len(stx.InitialFunds) > 0 {
		if err := moveSessionFunds(sv, base.FromAddress, saddr, stx.InitialFunds, height, base.TxId, "session_create_fund"); err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
	}

	rec := &pb.SessionRecord{
		SessionId:        sid,
		SessionAddress:   saddr,
		Owner:            base.FromAddress,
		SessionAlgo:      stx.SessionAlgo,
		SessionPublicKey: append([]byte(nil), stx.SessionPublicKey...),
		AllowedPairs:     pairs,
		MaxLeverage:      stx.MaxLeverage,
		CreateHeight:     height,
		ExpiresAtHeight:  stx.ExpiresAtHeight,
		Status:           pb.SessionStatus_SESSION_STATUS_ACTIVE,
	}
	if err := saveSessionRecord(sv, rec); err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	sv.Set(keys.KeyOwnerSession(base.FromAddress, sid), []byte{1})
	sv.Set(keys.KeySessionExpiry(stx.ExpiresAtHeight, sid), []byte{1})

	rc := &Receipt{TxID: base.TxId, Status: "SUCCEED", Logs: []string{fmt.Sprintf("session_create: id=%s addr=%s expires=%d", sid, saddr, stx.ExpiresAtHeight)}}
	return nil, rc, nil
}

type SessionFundTxHandler struct{}

func (h *SessionFundTxHandler) Kind() string            { return "session_fund" }
func (h *SessionFundTxHandler) Apply(_ *pb.AnyTx) error { return ErrNotImplemented }

func (h *SessionFundTxHandler) DryRun(tx *pb.AnyTx, sv StateView) ([]WriteOp, *Receipt, error) {
	wrap, ok := tx.GetContent().(*pb.AnyTx_SessionFundTx)
	if !ok || wrap.SessionFundTx == nil || wrap.SessionFundTx.Base == nil {
		return nil, failedReceipt(tx.GetBase(), "invalid session_fund tx"), errors.New("invalid session_fund tx")
	}
	stx := wrap.SessionFundTx
	base := stx.Base
	height := base.ExecutedHeight
	if !protocol.V11Active(networkChainIDFromView(sv), height) {
		return nil, failedReceipt(base, "v1.1 session key not active"), errors.New("v1.1 session key not active")
	}
	if len(stx.Funds) == 0 {
		return nil, failedReceipt(base, "session_fund requires at least one token amount"), errors.New("empty funds")
	}
	rec, exists, err := loadSessionRecord(sv, stx.SessionId)
	if err != nil || !exists || rec == nil {
		return nil, failedReceipt(base, "session not found"), errors.New("session not found")
	}
	if rec.Owner != base.FromAddress {
		return nil, failedReceipt(base, "only session owner can fund"), errors.New("permission denied")
	}
	if rec.Status != pb.SessionStatus_SESSION_STATUS_ACTIVE || height > rec.ExpiresAtHeight {
		return nil, failedReceipt(base, "cannot fund non-active session"), errors.New("session not active")
	}
	if err := moveSessionFunds(sv, base.FromAddress, rec.SessionAddress, stx.Funds, height, base.TxId, "session_fund"); err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	return nil, &Receipt{TxID: base.TxId, Status: "SUCCEED", Logs: []string{fmt.Sprintf("session_fund: id=%s count=%d", rec.SessionId, len(stx.Funds))}}, nil
}

type SessionWithdrawTxHandler struct{}

func (h *SessionWithdrawTxHandler) Kind() string            { return "session_withdraw" }
func (h *SessionWithdrawTxHandler) Apply(_ *pb.AnyTx) error { return ErrNotImplemented }

func (h *SessionWithdrawTxHandler) DryRun(tx *pb.AnyTx, sv StateView) ([]WriteOp, *Receipt, error) {
	wrap, ok := tx.GetContent().(*pb.AnyTx_SessionWithdrawTx)
	if !ok || wrap.SessionWithdrawTx == nil || wrap.SessionWithdrawTx.Base == nil {
		return nil, failedReceipt(tx.GetBase(), "invalid session_withdraw tx"), errors.New("invalid session_withdraw tx")
	}
	stx := wrap.SessionWithdrawTx
	base := stx.Base
	height := base.ExecutedHeight
	if !protocol.V11Active(networkChainIDFromView(sv), height) {
		return nil, failedReceipt(base, "v1.1 session key not active"), errors.New("v1.1 session key not active")
	}
	rec, exists, err := loadSessionRecord(sv, stx.SessionId)
	if err != nil || !exists || rec == nil {
		return nil, failedReceipt(base, "session not found"), errors.New("session not found")
	}
	if rec.Owner != base.FromAddress {
		return nil, failedReceipt(base, "only session owner can withdraw"), errors.New("permission denied")
	}
	if len(stx.Funds) == 0 {
		if _, err := sweepAllSessionAvailableToOwner(sv, rec, height, base.TxId); err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
	} else {
		if err := moveSessionFunds(sv, rec.SessionAddress, rec.Owner, stx.Funds, height, base.TxId, "session_withdraw"); err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
	}
	if rec.Status == pb.SessionStatus_SESSION_STATUS_CLOSING {
		if err := sweepClosingSession(sv, rec.SessionId, height); err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
	}
	return nil, &Receipt{TxID: base.TxId, Status: "SUCCEED", Logs: []string{fmt.Sprintf("session_withdraw: id=%s", rec.SessionId)}}, nil
}

type SessionRevokeTxHandler struct{}

func (h *SessionRevokeTxHandler) Kind() string            { return "session_revoke" }
func (h *SessionRevokeTxHandler) Apply(_ *pb.AnyTx) error { return ErrNotImplemented }

func (h *SessionRevokeTxHandler) DryRun(tx *pb.AnyTx, sv StateView) ([]WriteOp, *Receipt, error) {
	wrap, ok := tx.GetContent().(*pb.AnyTx_SessionRevokeTx)
	if !ok || wrap.SessionRevokeTx == nil || wrap.SessionRevokeTx.Base == nil {
		return nil, failedReceipt(tx.GetBase(), "invalid session_revoke tx"), errors.New("invalid session_revoke tx")
	}
	stx := wrap.SessionRevokeTx
	base := stx.Base
	height := base.ExecutedHeight
	if !protocol.V11Active(networkChainIDFromView(sv), height) {
		return nil, failedReceipt(base, "v1.1 session key not active"), errors.New("v1.1 session key not active")
	}
	rec, exists, err := loadSessionRecord(sv, stx.SessionId)
	if err != nil || !exists || rec == nil {
		return nil, failedReceipt(base, "session not found"), errors.New("session not found")
	}
	if rec.Owner != base.FromAddress {
		return nil, failedReceipt(base, "only session owner can revoke"), errors.New("permission denied")
	}
	deleted, err := closeOrDeleteSession(sv, rec, height, base.TxId, "session_revoke")
	if err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	stateText := "closing"
	if deleted {
		stateText = "deleted"
	}
	return nil, &Receipt{TxID: base.TxId, Status: "SUCCEED", Logs: []string{fmt.Sprintf("session_revoke: id=%s next=%s", rec.SessionId, stateText)}}, nil
}

                                                                                                                                                    
func cancelAllSessionOpenOrders(sv StateView, rec *pb.SessionRecord, height uint64, reason string) error {
	                  
	spotPfx := keys.KeySessionOpenSpotOrderPrefix(rec.SessionId)
	spotKVs, err := sv.Scan(spotPfx)
	if err != nil {
		return fmt.Errorf("scan session open spot orders: %w", err)
	}
	if len(spotKVs) > 0 {
		oids := make([]string, 0, len(spotKVs))
		for k := range spotKVs {
			oids = append(oids, strings.TrimPrefix(k, spotPfx))
		}
		sort.Strings(oids)
		ordKeys := make([]string, len(oids))
		for i, oid := range oids {
			ordKeys[i] = keys.KeyOrderState(oid)
		}
		rawOrders, getErr := stateViewGetMany(sv, ordKeys)
		if getErr != nil {
			return getErr
		}
		for _, oid := range oids {
			raw := rawOrders[keys.KeyOrderState(oid)]
			if len(raw) == 0 {
				sv.Del(keys.KeySessionOpenSpotOrder(rec.SessionId, oid))
				continue
			}
			var st pb.OrderState
			if err := unmarshalProtoCompat(raw, &st); err != nil {
				return err
			}
			if st.Status == pb.OrderStateStatus_ORDER_OPEN && !st.IsFilled {
				if err := cancelSpotOpenOrderState(sv, &st, height, reason+"_spot"); err != nil {
					return err
				}
			} else {
				sv.Del(keys.KeySessionOpenSpotOrder(rec.SessionId, oid))
			}
		}
	}

	                  
	futPfx := keys.KeySessionOpenFutureOrderPrefix(rec.SessionId)
	futKVs, err := sv.Scan(futPfx)
	if err != nil {
		return fmt.Errorf("scan session open future orders: %w", err)
	}
	if len(futKVs) > 0 {
		oids := make([]string, 0, len(futKVs))
		for k := range futKVs {
			oids = append(oids, strings.TrimPrefix(k, futPfx))
		}
		sort.Strings(oids)
		ordKeys := make([]string, len(oids))
		for i, oid := range oids {
			ordKeys[i] = keys.KeyFutureOrderState(oid)
		}
		rawOrders, getErr := stateViewGetMany(sv, ordKeys)
		if getErr != nil {
			return getErr
		}
		for _, oid := range oids {
			raw := rawOrders[keys.KeyFutureOrderState(oid)]
			if len(raw) == 0 {
				sv.Del(keys.KeySessionOpenFutureOrder(rec.SessionId, oid))
				continue
			}
			var st pb.FutureOrderState
			if err := proto.Unmarshal(raw, &st); err != nil {
				return err
			}
			if st.Status != pb.FutureOrderStatus_FUTURE_ORDER_OPEN {
				sv.Del(keys.KeySessionOpenFutureOrder(rec.SessionId, oid))
			} else if !st.IsClose {
				if _, _, err := cancelFutureOpenOrderState(sv, &st, height, reason+"_future"); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

                                                                                                                                                  
func sweepAllSessionAvailableToOwner(sv StateView, rec *pb.SessionRecord, height uint64, txID string) (hasNonZeroRemaining bool, err error) {
	pfx := keys.KeyBalancePrefix(rec.SessionAddress)
	kvs, err := sv.Scan(pfx)
	if err != nil {
		return false, fmt.Errorf("scan session balances: %w", err)
	}
	if len(kvs) == 0 {
		return false, nil
	}
	balKeys := make([]string, 0, len(kvs))
	for k := range kvs {
		balKeys = append(balKeys, k)
	}
	sort.Strings(balKeys)
	ledger := NewLedger(sv)
	for _, k := range balKeys {
		token := strings.TrimPrefix(k, pfx)
		if token == "" {
			continue
		}
		bal := GetBalance(sv, rec.SessionAddress, token)
		avail, parseErr := parseBalanceStrict("session available", bal.Balance)
		if parseErr != nil {
			return false, parseErr
		}
		if avail.Sign() > 0 {
			if err := ledger.Move(MoveRequest{
				Account: rec.SessionAddress, Token: token, Amount: avail,
				From: BucketAvailable, To: BucketExternal,
				Reason: "session_sweep_out", Height: height, TxID: txID,
			}); err != nil {
				return false, err
			}
			if err := ledger.Move(MoveRequest{
				Account: rec.Owner, Token: token, Amount: avail,
				From: BucketExternal, To: BucketAvailable,
				Reason: "session_sweep_in", Height: height, TxID: txID,
			}); err != nil {
				return false, err
			}
		}
		after := GetBalance(sv, rec.SessionAddress, token)
		if tokenBalanceAllZero(after) {
			sv.Del(k)
		} else {
			hasNonZeroRemaining = true
		}
	}
	return hasNonZeroRemaining, nil
}

func tokenBalanceAllZero(b *pb.TokenBalance) bool {
	if b == nil {
		return true
	}
	isZero := func(s string) bool { return s == "" || s == "0" }
	return isZero(b.Balance) && isZero(b.OrderFrozenBalance) &&
		isZero(b.MinerLockedBalance) && isZero(b.LiquidLockedBalance) &&
		isZero(b.WitnessLockedBalance) && isZero(b.LeverageLockedBalance)
}

func sessionHasOpenFuturePositions(sv StateView, sessionAddr string) (bool, error) {
	entries, err := scanStateViewOrdered(sv, keys.KeyFutureOwnerPositionPrefix(sessionAddr), 1, false)
	if err != nil {
		return false, err
	}
	return len(entries) > 0, nil
}

                                                                                                                                                                  
func closeOrDeleteSession(sv StateView, rec *pb.SessionRecord, height uint64, txID, reason string) (deleted bool, err error) {
	if err := cancelAllSessionOpenOrders(sv, rec, height, reason); err != nil {
		return false, err
	}
	hasRemainingBucket, err := sweepAllSessionAvailableToOwner(sv, rec, height, txID)
	if err != nil {
		return false, err
	}
	sv.Del(keys.KeySessionExpiry(rec.ExpiresAtHeight, rec.SessionId))

	hasOpenPos, err := sessionHasOpenFuturePositions(sv, rec.SessionAddress)
	if err != nil {
		return false, err
	}
	if !hasOpenPos && !hasRemainingBucket {
		deleteSessionCompletely(sv, rec)
		return true, nil
	}
	rec.Status = pb.SessionStatus_SESSION_STATUS_CLOSING
	if rec.ClosedHeight == 0 {
		rec.ClosedHeight = height
	}
	if err := saveSessionRecord(sv, rec); err != nil {
		return false, err
	}
	return false, nil
}

func deleteSessionCompletely(sv StateView, rec *pb.SessionRecord) {
	sv.Del(keys.KeySession(rec.SessionId))
	sv.Del(keys.KeyOwnerSession(rec.Owner, rec.SessionId))
	sv.Del(keys.KeySessionExpiry(rec.ExpiresAtHeight, rec.SessionId))
	sv.Del(keys.KeyAccount(rec.SessionAddress))
}
