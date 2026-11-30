package runtime

import (
	"bytes"
	"sort"
	"strings"
	"testing"

	"dex/frost/chain"
	"dex/frost/guardian"
	"dex/frost/runtime/types"
	"dex/keys"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

type canonicalMapReader struct {
	data    map[string][]byte
	chainID uint64
}

func (r canonicalMapReader) NetworkChainID() uint64 { return r.chainID }
func (r canonicalMapReader) Get(k string) ([]byte, bool, error) {
	v, ok := r.data[k]
	return append([]byte(nil), v...), ok && len(v) > 0, nil
}
func (r canonicalMapReader) Scan(prefix string, fn func(string, []byte) bool) error {
	ks := make([]string, 0)
	for k := range r.data {
		if strings.HasPrefix(k, prefix) {
			ks = append(ks, k)
		}
	}
	sort.Strings(ks)
	for _, k := range ks {
		if !fn(k, append([]byte(nil), r.data[k]...)) {
			break
		}
	}
	return nil
}

func TestCanonicalGuardianResolveAndListPendingAllKinds(t *testing.T) {
	for _, kind := range formalGuardianNodeKinds {
		t.Run(kind, func(t *testing.T) {
			f := formalGuardianNode(t, kind)
			req := f.request
			if kind == "btc-withdraw" || kind == "account-withdraw" {
				jobID, err := canonicalWithdrawSessionJob(req.JobID)
				if err != nil {
					t.Fatal(err)
				}
				req.JobID = jobID
			} else {
				req.JobID = chain.MigrationID(req.Chain, req.VaultID, req.Epoch+1)
			}
			                                                                        
			delete(f.data, keys.KeyLatestHeight())
			if !IsCanonicalGuardianRequest(req) {
				t.Fatalf("expected canonical request, got %+v", req)
			}
			scanReader := canonicalMapReader{data: f.data, chainID: types.NetworkChainID(f.reader)}
			intent, err := ResolveCanonicalGuardianIntent(scanReader, req)
			if err != nil {
				t.Fatalf("ResolveCanonicalGuardianIntent(%s): %v", kind, err)
			}
			if !sameSigningMatrix(intent.Messages, f.messages) || !bytes.Equal(intent.PublicKey, f.guardian) {
				t.Fatalf("canonical intent mismatch for %s", kind)
			}
			                                                                  
			if IsCanonicalGuardianRequest(f.request) && f.request.JobID != req.JobID {
				t.Fatalf("round-qualified request treated as canonical: %s", f.request.JobID)
			}
			pending, err := ListPendingGuardianRequests(scanReader)
			if err != nil {
				t.Fatalf("ListPendingGuardianRequests(%s): %v", kind, err)
			}
			if len(pending) != 1 || pending[0].JobID != req.JobID || pending[0].Chain != req.Chain || !bytes.Equal(pending[0].TemplateHash, req.TemplateHash) {
				t.Fatalf("unexpected pending list for %s: %+v", kind, pending)
			}
			                                                                      
			sigKey := keys.KeyFrostGuardianSignature(req.Chain, req.VaultID, req.Epoch, req.JobID, req.TemplateHash)
			raw, _ := proto.Marshal(&pb.FrostGuardianSignatureState{Chain: req.Chain, VaultId: req.VaultID, KeyEpoch: req.Epoch, JobId: req.JobID, TemplateHash: req.TemplateHash})
			f.data[sigKey] = raw
			pendingAfter, err := ListPendingGuardianRequests(scanReader)
			if err != nil || len(pendingAfter) != 0 {
				t.Fatalf("expected empty pending list after recording signature, got %+v err=%v", pendingAfter, err)
			}
		})
	}
}

func TestCanonicalGuardianRejectsUnboundNetwork(t *testing.T) {
	f := formalGuardianNode(t, "btc-withdraw")
	req := f.request
	req.JobID, _ = canonicalWithdrawSessionJob(req.JobID)
	unbound := formalCapabilitylessReader{source: f.reader}
	if _, err := ResolveCanonicalGuardianIntent(unbound, req); err == nil {
		t.Fatal("accepted unbound network reader")
	}
	if _, err := ListPendingGuardianRequests(unbound); err == nil {
		t.Fatal("listed pending requests on unbound network reader")
	}
	if IsCanonicalGuardianRequest(guardian.Request{Chain: "btc", VaultID: 0, Epoch: 1, JobID: "migration_btc_0_2_r0", TemplateHash: bytes.Repeat([]byte{1}, 32)}) {
		t.Fatal("accepted round-suffixed migration ID as canonical")
	}
}
