package consensus

import (
	"crypto/sha256"
	"dex/interfaces"
	"dex/pb"
	"dex/types"
	"encoding/binary"
	"fmt"
	"time"
)

const (
	QueryRelayVersion          uint32 = 1
	QueryRelayMaxPayloadBytes         = 4096
	QueryRelayMaxResponseBytes        = 4096
	QueryRelayForwardTimeout          = 800 * time.Millisecond
	queryRelayDigestDomain            = "DEX_QUERY_RELAY_V1"
)

                                                                           
                                                                               
type QueryRelayTransport interface {
	SendRelayedPullQuery(relay, target types.NodeID, msg types.Message) error
	SendRelayedAcceptedFrontier(relay, target types.NodeID, query AcceptedFrontierQuery, callback func(AcceptedFrontierVote)) error
	IsRelayCandidateHealthy(peer types.NodeID) bool
}

                                                                                
                                                             
func ComputeQueryRelayDigest(env *pb.QueryRelayEnvelope) []byte {
	h := sha256.New()
	writeLenPrefixed := func(s string) {
		var u4 [4]byte
		binary.BigEndian.PutUint32(u4[:], uint32(len(s)))
		h.Write(u4[:])
		h.Write([]byte(s))
	}
	h.Write([]byte(queryRelayDigestDomain))
	var u4 [4]byte
	var u8 [8]byte
	if env != nil {
		binary.BigEndian.PutUint32(u4[:], env.Version)
		h.Write(u4[:])
		binary.BigEndian.PutUint64(u8[:], env.ChainId)
		h.Write(u8[:])
		binary.BigEndian.PutUint32(u4[:], uint32(env.Kind))
		h.Write(u4[:])
		writeLenPrefixed(env.Sender)
		writeLenPrefixed(env.Target)
		binary.BigEndian.PutUint32(u4[:], env.Hop)
		h.Write(u4[:])
		payloadHash := sha256.Sum256(env.Payload)
		h.Write(payloadHash[:])
	}
	return h.Sum(nil)
}

                                                                         
                                                                      
func ValidateQueryRelayEnvelopeShape(env *pb.QueryRelayEnvelope) error {
	if env == nil {
		return fmt.Errorf("nil QueryRelayEnvelope")
	}
	if env.Version != QueryRelayVersion {
		return fmt.Errorf("unsupported QueryRelayEnvelope version %d", env.Version)
	}
	if env.ChainId != pb.GetDefaultChainID() {
		return fmt.Errorf("QueryRelayEnvelope chain ID %d does not match %d", env.ChainId, pb.GetDefaultChainID())
	}
	if env.Kind != pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY &&
		env.Kind != pb.QueryRelayKind_QUERY_RELAY_KIND_ACCEPTED_FRONTIER {
		return fmt.Errorf("unsupported QueryRelayEnvelope kind %v", env.Kind)
	}
	if env.Hop > 1 {
		return fmt.Errorf("QueryRelayEnvelope hop %d exceeds 1-hop limit", env.Hop)
	}
	if env.Sender == "" || env.Target == "" || env.Sender == env.Target {
		return fmt.Errorf("invalid QueryRelayEnvelope sender=%q target=%q", env.Sender, env.Target)
	}
	if len(env.Payload) == 0 || len(env.Payload) > QueryRelayMaxPayloadBytes {
		return fmt.Errorf("invalid QueryRelayEnvelope payload length %d", len(env.Payload))
	}
	if len(env.Signature) == 0 {
		return fmt.Errorf("missing QueryRelayEnvelope signature")
	}
	return nil
}

                                                               
func SignQueryRelayEnvelope(env *pb.QueryRelayEnvelope, signer interfaces.NodeSigner) error {
	if env == nil || signer == nil {
		return fmt.Errorf("nil relay envelope or signer")
	}
	sig, err := signer.Sign(ComputeQueryRelayDigest(env))
	if err != nil {
		return fmt.Errorf("sign QueryRelayEnvelope: %w", err)
	}
	env.Signature = sig
	return nil
}

                                                                               
func VerifyQueryRelayEnvelope(env *pb.QueryRelayEnvelope) error {
	if err := ValidateQueryRelayEnvelopeShape(env); err != nil {
		return err
	}
	if !VerifyChitSignature(env.Sender, ComputeQueryRelayDigest(env), env.Signature) {
		return fmt.Errorf("invalid QueryRelayEnvelope signature for sender %s", env.Sender)
	}
	return nil
}
