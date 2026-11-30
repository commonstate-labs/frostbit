package consensus

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"dex/config"
	"dex/interfaces"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/sender"
	"dex/types"
	"google.golang.org/protobuf/proto"
)

func singleProbeSession(t *testing.T, qm *QueryManager) *probationProbeSession {
	t.Helper()
	var session *probationProbeSession
	qm.probeSessions.Range(func(_, value any) bool {
		if session != nil {
			t.Fatal("unexpected extra probe session")
		}
		session = value.(*probationProbeSession)
		return true
	})
	if session == nil {
		t.Fatal("probe session missing")
	}
	return session
}

func awaitProbeCondition(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("probe did not complete")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestProbationProbeProductionDeliveryCompletion(t *testing.T) {
	for _, mode := range []string{"delivered", "http-failed", "pending-at-deadline", "paused"} {
		t.Run(mode, func(t *testing.T) {
			requestReceived := make(chan *pb.PullQuery, 1)
			release := make(chan struct{})
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				query := &pb.PullQuery{}
				if err := proto.Unmarshal(body, query); err != nil {
					t.Error(err)
					return
				}
				requestReceived <- query
				if mode == "pending-at-deadline" {
					<-release
				}
				if mode == "http-failed" {
					w.WriteHeader(http.StatusServiceUnavailable)
				}
			}))
			defer server.Close()
			defer unblock()
			endpoint := types.NodeID(strings.TrimPrefix(server.URL, "https://"))
			cfg := config.DefaultConfig()
			queue := sender.NewSendQueue(1, 128, server.Client(), 0, "requester", logs.NewNodeLogger(t.Name(), 0), cfg)
			defer queue.Stop()
			transport := &RealTransport{address: "requester", nodeID: "requester",
				senderManager: &sender.SenderManager{SendQueue: queue}, signer: newTestKeyManager(t)}
			if mode == "paused" {
				transport.paused.Store(1)
			}
			recorder := &probationProbeReportRecorder{}
			qm := &QueryManager{nodeID: "requester", transport: transport,
				config: &ConsensusConfig{QueryTimeout: time.Hour}, livenessReporter: recorder,
				livenessTracker: &addressMembershipTracker{states: map[string]int{"requester": 1, string(endpoint): 0}}}
			qm.issueProbationProbe(10, []byte("seed"), 2, ConsensusPollParams{K: 1, Beta: 1})
			session := singleProbeSession(t, qm)
			if mode != "paused" {
				select {
				case query := <-requestReceived:
					if query.BlockId != "" || query.Responder != string(endpoint) || len(query.Signature) == 0 || !reflect.DeepEqual(query.Nonce, session.queryNonce) {
						t.Fatal("production probe lost its signed identity/session context")
					}
				case <-time.After(3 * time.Second):
					t.Fatal("probe never reached loopback HTTP server")
				}
			}
			if mode == "delivered" {
				awaitProbeCondition(t, func() bool { _, ok := session.delivered.Load(endpoint); return ok })
			} else if mode != "pending-at-deadline" {
				awaitProbeCondition(t, func() bool { _, ok := session.failed.Load(endpoint); return ok })
			}
			qm.finishProbationProbe(session)
			unblock()
			queue.Stop()                                                       
			want := []string(nil)
			if mode == "delivered" {
				want = []string{string(endpoint)}
			}
			if !reflect.DeepEqual(recorder.sampled, want) || !reflect.DeepEqual(recorder.offline, want) {
				t.Fatalf("mode=%s sampled=%v offline=%v want=%v", mode, recorder.sampled, recorder.offline, want)
			}
			if _, alive := qm.probeSessions.Load(session.requestID); alive {
				t.Fatal("late completion revived session")
			}
		})
	}
}

type legacyProbationTransport struct{ interfaces.Transport }

func (legacyProbationTransport) Send(types.NodeID, types.Message) error { return nil }

func TestProbationProbeLegacyAdmissionDoesNotProveDelivery(t *testing.T) {
	recorder := &probationProbeReportRecorder{}
	qm := &QueryManager{nodeID: "requester", transport: legacyProbationTransport{},
		config: &ConsensusConfig{QueryTimeout: time.Hour}, livenessReporter: recorder,
		livenessTracker: &addressMembershipTracker{states: map[string]int{"requester": 1, "probation": 0}}}
	qm.issueProbationProbe(10, nil, 1, ConsensusPollParams{K: 1, Beta: 1})
	qm.finishProbationProbe(singleProbeSession(t, qm))
	if len(recorder.sampled)+len(recorder.offline) != 0 {
		t.Fatal("legacy nil Send return became remote-offline evidence")
	}
}

func TestProbationProbeCompletionCannotOverwriteOrReviveSession(t *testing.T) {
	for _, mode := range []string{"double-callback", "deadline-before-callback", "replaced-session", "concurrent-expiry"} {
		t.Run(mode, func(t *testing.T) {
			recorder := &probationProbeReportRecorder{}
			qm := &QueryManager{livenessReporter: recorder}
			session := &probationProbeSession{requestID: 1, targets: map[types.NodeID]struct{}{"peer": {}}}
			qm.probeSessions.Store(uint32(1), session)
			switch mode {
			case "double-callback":
				qm.completeProbationProbeSend(session, "peer", errors.New("queue failure"))
				qm.completeProbationProbeSend(session, "peer", nil)
			case "deadline-before-callback":
				session.deadline = time.Now().Add(-time.Second)
				qm.completeProbationProbeSend(session, "peer", nil)
			case "replaced-session":
				qm.probeSessions.Store(uint32(1), &probationProbeSession{requestID: 1})
				qm.completeProbationProbeSend(session, "peer", nil)
			case "concurrent-expiry":
				var wg sync.WaitGroup
				for i := 0; i < 20; i++ {
					wg.Add(2)
					go func() { defer wg.Done(); qm.completeProbationProbeSend(session, "peer", errors.New("expired queue")) }()
					go func() { defer wg.Done(); qm.finishProbationProbe(session) }()
				}
				wg.Wait()
			}
			qm.finishProbationProbe(session)
			if len(recorder.sampled)+len(recorder.offline) != 0 {
				t.Fatalf("local failure/stale completion became evidence: %+v", recorder)
			}
		})
	}
}

func TestProbationProbeVerifiedResponseBeatsFailureButNotDeadline(t *testing.T) {
	for _, expired := range []bool{false, true} {
		t.Run(map[bool]string{false: "live-after-send-failure", true: "deadline-before-timer"}[expired], func(t *testing.T) {
			ClearNodePublicKeys()
			SetNodePublicKeyResolver(nil)
			defer func() { ClearNodePublicKeys(); SetNodePublicKeyResolver(nil) }()
			key := newTestKeyManager(t)
			SetNodePublicKeyResolver(func(node string) ([]byte, bool) { return key.PublicKeyBytes(), node == "peer" })
			reporter := liveness.NewLocalReporter(responseIndexResolver{"peer": 7})
			engine := &queryManagerSigEngine{}
			qm := &QueryManager{nodeID: "requester", engine: engine, livenessReporter: reporter}
			nonce := queryManagerTestNonce(71)
			session := &probationProbeSession{requestID: 71, height: 4, vrfSeed: []byte("seed"), seqID: 2,
				queryNonce: nonce, targets: map[types.NodeID]struct{}{"peer": {}}, deadline: time.Now().Add(time.Hour)}
			qm.probeSessions.Store(uint32(71), session)
			qm.completeProbationProbeSend(session, "peer", errors.New("HTTP completion failed"))
			if expired {
				session.deadline = time.Now().Add(-time.Second)
			}
			signature, err := key.Sign(queryManagerTestChitDigest(71, "requester", "peer", "", 4, "", 0, nonce))
			if err != nil {
				t.Fatal(err)
			}
			msg := types.Message{From: "peer", RequestID: 71, PreferredIDHeight: 4, QueryNonce: nonce, ChitSignature: signature}
			qm.handleProbationProbeChit(msg)
			qm.handleProbationProbeChit(msg)
			qm.finishProbationProbe(session)
			sampled, offline, online := reporter.GetLivenessReportsWithOnline()
			if expired {
				if len(sampled)+len(offline)+len(online) != 0 {
					t.Fatal("late signed response revived expired probe before timer ran")
				}
			} else if !reflect.DeepEqual(sampled, []uint32{7}) || !reflect.DeepEqual(online, []uint32{7}) || len(offline) != 0 {
				t.Fatalf("real response did not override local failure: s=%v o=%v n=%v", sampled, offline, online)
			}
			if engine.submitted != 0 {
				t.Fatal("probation response entered ordinary consensus")
			}
		})
	}
}
