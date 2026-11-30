package sender

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dex/pb"
)

func TestProbationPullQueryCompletionTracksTerminalQueueOutcome(t *testing.T) {
	for _, mode := range []string{"success", "http-error", "expired", "health-skip", "stopped"} {
		t.Run(mode, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.URL.Path != "/pullquery" {
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				if mode == "http-error" {
					w.WriteHeader(http.StatusServiceUnavailable)
				}
			}))
			defer server.Close()
			endpoint := strings.TrimPrefix(server.URL, "https://")
			                                                                  
			                                                                     
			queue := newControlWorkerTestQueue(t, 0, 1, 8)
			queue.httpClient = server.Client()
			manager := &SenderManager{SendQueue: queue, cfg: queue.cfg}
			var calls atomic.Int32
			completed := make(chan error, 2)
			if mode == "stopped" {
				queue.Stop()
			}
			err := manager.PullQueryWithCompletion(endpoint, &pb.PullQuery{RequestId: 91}, func(err error) {
				calls.Add(1)
				completed <- err
			})
			if mode == "stopped" {
				if err == nil {
					t.Fatal("stopped queue admitted probe")
				}
			} else {
				if err != nil || calls.Load() != 0 {
					t.Fatalf("admission must not complete delivery: err=%v calls=%d", err, calls.Load())
				}
				task := queue.controlQueue.pop(controlTaskReady)
				if task == nil {
					t.Fatal("probe was not queued")
				}
				switch mode {
				case "expired":
					task.CreatedAt = time.Now().Add(-time.Hour)
					queue.dropExpiredTask(task, "control")
				case "health-skip":
					queue.peerHealth.recordResult(endpoint, &fakeNetTimeout{})
					queue.peerHealth.recordResult(endpoint, &fakeNetTimeout{})
					if !queue.shouldSkipForPeerHealth(task, time.Now(), "control") {
						t.Fatal("health gate did not skip queued probe")
					}
				default:
					if !queue.tryAcquireInflight(endpoint, "control") {
						t.Fatal("failed to reserve send slot")
					}
					queue.sendAcquiredTask(task, 0, "control")
				}
				                                                               
				                                                                           
				task.finish()
				task.fail(http.ErrHandlerTimeout)
			}
			result := awaitControlTest(t, completed)
			if (result == nil) != (mode == "success") || calls.Load() != 1 {
				t.Fatalf("completion mode=%s err=%v calls=%d", mode, result, calls.Load())
			}
			wantRequests := int32(0)
			if mode == "success" || mode == "http-error" {
				wantRequests = 1
			}
			if requests.Load() != wantRequests {
				t.Fatalf("requests=%d want=%d", requests.Load(), wantRequests)
			}
		})
	}
}
