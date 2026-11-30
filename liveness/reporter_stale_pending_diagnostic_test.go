package liveness

import (
	"dex/interfaces"
	"testing"
)

type stalePendingDiagnosticResolver struct{}

func (stalePendingDiagnosticResolver) GetMinerIndex(address string) (uint32, bool) {
	return 7, address == "probation"
}

                                                                          
                                                                              
func TestLocalReporterStalePendingOnlineRegression(t *testing.T) {
	reporter := NewLocalReporter(stalePendingDiagnosticResolver{})
	reporter.ReportLivenessAt(interfaces.LivenessObservationSource{Height: 10}, []string{"probation"}, nil, []string{"probation"})
	for i := 0; i < 1000; i++ {
		reporter.ReportLivenessAt(interfaces.LivenessObservationSource{Height: 10, SeqID: uint32(i + 1)}, []string{"probation"}, []string{"probation"}, nil)
	}
	sampled, offline, online := reporter.GetLivenessReportsAt(11)
	if len(sampled) != 1 || sampled[0] != 7 || len(offline) != 1 || offline[0] != 7 || len(online) != 0 {
		t.Fatalf("old online survived newer source: sampled=%v offline=%v online=%v", sampled, offline, online)
	}
}
