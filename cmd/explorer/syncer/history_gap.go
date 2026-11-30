package syncer

import (
	"context"
	"fmt"
)

                                                                             
                                                                         
                                                              
type gapProbe struct {
	sourceVersion uint64
	localDB       bool
	start         uint64
	next          uint64
}

const historyGapProbeBudget = 32

func newGapProbe(version uint64, localDB bool, start uint64) gapProbe {
	return gapProbe{sourceVersion: version, localDB: localDB, start: start, next: start + 1}
}

func (p *gapProbe) matches(version uint64, localDB bool, start uint64) bool {
	return p.start == start && p.sourceVersion == version && p.localDB == localDB
}

func (p *gapProbe) find(ctx context.Context, tip uint64, load blockLoader) (uint64, *finalizedBlock, error) {
	for n := 0; n < historyGapProbeBudget && p.next <= tip; n++ {
		if err := ctx.Err(); err != nil {
			return 0, nil, err
		}
		block, err := load(ctx, p.next)
		if err == nil && (block == nil || block.Block.GetHeader().GetHeight() != p.next || block.ReadModel == nil) {
			return 0, nil, fmt.Errorf("source returned invalid finalized block at height %d", p.next)
		}
		if !historyUnavailable(err) {
			return p.next, block, err
		}
		                                                                
		                                                             
		if p.next == tip {
			break
		}
		p.next++
	}
	return 0, nil, nil
}
