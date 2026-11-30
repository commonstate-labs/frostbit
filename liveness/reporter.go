package liveness

import (
	iface "dex/interfaces"
	"dex/protocol"
	"sort"
	"sync"
)

var _ iface.LivenessLocalReporter = (*LocalReporter)(nil)
var _ iface.LivenessAtomicReportSink = (*LocalReporter)(nil)
var _ iface.LivenessAtomicHeaderReporter = (*LocalReporter)(nil)
var _ iface.LivenessOnlineReportSink = (*LocalReporter)(nil)
var _ iface.LivenessOnlineHeaderReporter = (*LocalReporter)(nil)
var _ iface.LivenessSourcedReportSink = (*LocalReporter)(nil)
var _ iface.LivenessSourcedInvalidator = (*LocalReporter)(nil)
var _ iface.LivenessHeightHeaderReporter = (*LocalReporter)(nil)

                                                                                    
type MinerIndexResolver interface {
	GetMinerIndex(address string) (uint32, bool)
}

                                                                                   
                                                             
type LocalReporter struct {
	resolver MinerIndexResolver

	pendingMu         sync.Mutex
	pending           map[uint32]pendingObservation
	nextIndex         uint32
	latestDrainHeight uint64
	drainHeightSet    bool

	                                                                           
	                                                                          
	legacyBatch       *livenessReportBatch
	legacySampleRead  bool
	legacyOfflineRead bool
}

type pendingObservation struct {
	offline   bool
	online    bool
	source    iface.LivenessObservationSource
	hasSource bool
	pending   bool
}

type livenessReportBatch struct {
	sampled []uint32
	offline []uint32
	online  []uint32
}

func NewLocalReporter(resolver MinerIndexResolver) *LocalReporter {
	return &LocalReporter{resolver: resolver, pending: make(map[uint32]pendingObservation)}
}

func (r *LocalReporter) ReportSampled(addresses []string) {
	r.ReportLivenessWithOnline(addresses, nil, nil)
}

func (r *LocalReporter) ReportOffline(addresses []string) {
	r.ReportLivenessWithOnline(nil, addresses, nil)
}

                                                                              
                                                                      
func (r *LocalReporter) ReportLiveness(sampled, offline []string) {
	r.ReportLivenessWithOnline(sampled, offline, nil)
}

func (r *LocalReporter) ReportLivenessWithOnline(sampled, offline, online []string) {
	r.reportObservations(iface.LivenessObservationSource{}, false, true, r.resolveObservations(sampled, offline, online))
}

func (r *LocalReporter) ReportLivenessAt(source iface.LivenessObservationSource, sampled, offline, online []string) {
	r.reportObservations(source, true, true, r.resolveObservations(sampled, offline, online))
}

func (r *LocalReporter) InvalidateLivenessAt(source iface.LivenessObservationSource, addresses []string) {
	r.reportObservations(source, true, false, r.resolveObservations(addresses, nil, nil))
}

func (r *LocalReporter) reportObservations(source iface.LivenessObservationSource, sourced, publish bool, observations map[uint32]pendingObservation) {
	if r == nil || len(observations) == 0 {
		return
	}
	r.pendingMu.Lock()
	defer r.pendingMu.Unlock()
	r.ensurePendingLocked()
	if sourced && r.drainHeightSet && observationTooOld(source.Height, r.latestDrainHeight) {
		return
	}
	for idx, incoming := range observations {
		incoming.source, incoming.hasSource, incoming.pending = source, sourced, publish
		previous, exists := r.pending[idx]
		if !exists || (sourced && !previous.hasSource) || (sourced && source.Compare(previous.source) > 0) {
			r.pending[idx] = incoming
			continue
		}
		if previous.hasSource && (!sourced || source.Compare(previous.source) < 0) {
			continue
		}
		                                                                      
		                                                                         
		                                                                       
		if incoming.online && !previous.online {
			previous.online, previous.offline, previous.pending = true, false, true
		} else if incoming.offline && !previous.online && previous.pending {
			previous.offline = true
		}
		r.pending[idx] = previous
	}
}

func observationTooOld(sourceHeight, targetHeight uint64) bool {
	return targetHeight > 0 && sourceHeight < targetHeight-1
}

                                                                            
                                                                             
                                                                          
                             
func (r *LocalReporter) GetLivenessReports() (sampled, offline []uint32) {
	sampled, offline, _ = r.GetLivenessReportsWithOnline()
	return sampled, offline
}

func (r *LocalReporter) GetLivenessReportsWithOnline() (sampled, offline, online []uint32) {
	if r == nil {
		return nil, nil, nil
	}
	r.pendingMu.Lock()
	defer r.pendingMu.Unlock()
	batch := r.drainBatchLocked(nil)
	return append([]uint32(nil), batch.sampled...), append([]uint32(nil), batch.offline...), append([]uint32(nil), batch.online...)
}

func (r *LocalReporter) GetLivenessReportsAt(height uint64) (sampled, offline, online []uint32) {
	if r == nil {
		return nil, nil, nil
	}
	r.pendingMu.Lock()
	defer r.pendingMu.Unlock()
	if !r.drainHeightSet || height > r.latestDrainHeight {
		r.latestDrainHeight, r.drainHeightSet = height, true
	}
	batch := r.drainBatchLocked(&height)
	return batch.sampled, batch.offline, batch.online
}

func (r *LocalReporter) GetSampledReports() []uint32 {
	return r.getLegacyReportSide(true)
}

func (r *LocalReporter) GetOfflineReports() []uint32 {
	return r.getLegacyReportSide(false)
}

func (r *LocalReporter) resolveObservations(sampled, offline, online []string) map[uint32]pendingObservation {
	if r == nil || r.resolver == nil {
		return nil
	}
	                                                                          
	                                                                                
	addresses := make(map[string]uint8, len(sampled)+len(offline)+len(online))
	for _, addr := range sampled {
		addresses[addr] |= 1
	}
	for _, addr := range offline {
		addresses[addr] |= 2
	}
	for _, addr := range online {
		addresses[addr] |= 4
	}
	indexes := make(map[uint32]pendingObservation, len(addresses))
	for addr, flags := range addresses {
		if addr == "" {
			continue
		}
		if idx, ok := r.resolver.GetMinerIndex(addr); ok {
			observation := indexes[idx]
			observation.online = observation.online || flags&4 != 0
			observation.offline = !observation.online && (observation.offline || flags&2 != 0)
			indexes[idx] = observation
		}
	}
	return indexes
}

func (r *LocalReporter) getLegacyReportSide(sampled bool) []uint32 {
	if r == nil {
		return nil
	}
	r.pendingMu.Lock()
	defer r.pendingMu.Unlock()
	if r.legacyBatch == nil {
		batch := r.drainBatchLocked(nil)
		r.legacyBatch = &batch
		r.legacySampleRead = false
		r.legacyOfflineRead = false
	}
	var out []uint32
	if sampled {
		if !r.legacySampleRead {
			out = append([]uint32(nil), r.legacyBatch.sampled...)
			r.legacySampleRead = true
		}
	} else if !r.legacyOfflineRead {
		out = append([]uint32(nil), r.legacyBatch.offline...)
		r.legacyOfflineRead = true
	}
	if r.legacySampleRead && r.legacyOfflineRead {
		r.legacyBatch = nil
	}
	return out
}

func (r *LocalReporter) ensurePendingLocked() {
	if r.pending == nil {
		r.pending = make(map[uint32]pendingObservation)
	}
}

func (r *LocalReporter) drainBatchLocked(height *uint64) livenessReportBatch {
	r.ensurePendingLocked()
	if len(r.pending) == 0 {
		return livenessReportBatch{}
	}
	indexes := make([]uint32, 0, len(r.pending))
	for idx, observation := range r.pending {
		if height != nil {
			if !observation.hasSource || observationTooOld(observation.source.Height, r.latestDrainHeight) {
				delete(r.pending, idx)
				continue
			}
			if observation.source.Height > *height {
				continue
			}
		}
		if !observation.pending {
			continue
		}
		indexes = append(indexes, idx)
	}
	if len(indexes) == 0 {
		return livenessReportBatch{}
	}
	sort.Slice(indexes, func(i, j int) bool { return indexes[i] < indexes[j] })
	start := sort.Search(len(indexes), func(i int) bool { return indexes[i] >= r.nextIndex })
	limit := protocol.MaxLivenessReportsPerBlock
	if limit > len(indexes) {
		limit = len(indexes)
	}
	batch := livenessReportBatch{
		sampled: make([]uint32, 0, limit),
		offline: make([]uint32, 0, limit),
		online:  make([]uint32, 0, limit),
	}
	for i := 0; i < limit; i++ {
		idx := indexes[(start+i)%len(indexes)]
		observation := r.pending[idx]
		batch.sampled = append(batch.sampled, idx)
		if observation.offline {
			batch.offline = append(batch.offline, idx)
		}
		if observation.online {
			batch.online = append(batch.online, idx)
		}
		if observation.hasSource {
			observation.pending = false
			r.pending[idx] = observation
		} else {
			delete(r.pending, idx)
		}
	}
	last := batch.sampled[len(batch.sampled)-1]
	if last == ^uint32(0) {
		r.nextIndex = 0
	} else {
		r.nextIndex = last + 1
	}
	                                                                 
	sort.Slice(batch.sampled, func(i, j int) bool { return batch.sampled[i] < batch.sampled[j] })
	sort.Slice(batch.offline, func(i, j int) bool { return batch.offline[i] < batch.offline[j] })
	sort.Slice(batch.online, func(i, j int) bool { return batch.online[i] < batch.online[j] })
	return batch
}
