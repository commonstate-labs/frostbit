package indexdb

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cockroachdb/pebble"
)

const depthWindowMinutes = 24 * 60

type depthPublication struct {
	Minute                              int64
	Height                              uint64
	Samples, MarketsVisited, RankWrites int
}

type SpotDepthRank struct {
	Pair, BaseToken, QuoteToken, Depth string
	ActiveHours                        int
}
type SpotDepthStatus struct {
	Samples                    int
	AsOf                       time.Time
	Height                     uint64
	CompleteBook               bool
	marketsVisited, rankWrites int
}
type depthObservations struct {
	Minutes []int64
	Height  uint64
}

func (c *depthObservations) last() int64 {
	if len(c.Minutes) == 0 {
		return 0
	}
	return c.Minutes[len(c.Minutes)-1]
}

type depthRun struct {
	At          int64
	Base, Quote string
}
type bookWindow struct {
	Changes     []depthRun
	FillMinutes []int64
}

                                                                          
                                                                            
type depthVersion struct {
	At                    int64
	Current, Previous     *bookWindow
	BaseScore, QuoteScore string `json:",omitempty"`
	Hours                 int    `json:",omitempty"`
	Due                   int64  `json:",omitempty"`
}

func readDepthJSON(r pebble.Reader, key string, target any) error {
	raw, err := getIndexValue(r, key)
	if err != nil || raw == "" {
		return err
	}
	return json.Unmarshal([]byte(raw), target)
}
func setDepthJSON(b *IndexBatch, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return b.SetBytes(key, raw)
}
func pruneDepthRuns(r []depthRun, first int64) []depthRun {
	i := sort.Search(len(r), func(i int) bool { return r[i].At >= first })
	if i > 0 && (i == len(r) || r[i].At > first) {
		i--
	}
	return r[i:]
}
func compareUnsigned(a, b string) int {
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return strings.Compare(a, b)
}

                                                                              
                                                                      
func depthMedian(runs []depthRun, clock []int64, quote bool) string {
	n := len(clock)
	if n == 0 || len(runs) == 0 {
		return "0"
	}
	if len(runs) == 1 && runs[0].At <= clock[0] {
		if quote {
			return runs[0].Quote
		}
		return runs[0].Base
	}
	weights := make(map[string]int, min(len(runs)+1, n))
	at := 0
	value := "0"
	for _, run := range runs {
		right := sort.Search(n, func(i int) bool { return clock[i] >= run.At })
		if right > at {
			weights[value] += right - at
			at = right
		}
		if quote {
			value = run.Quote
		} else {
			value = run.Base
		}
	}
	if n > at {
		weights[value] += n - at
	}
	if len(weights) == 1 {
		for k := range weights {
			return k
		}
	}
	values := make([]string, 0, len(weights))
	for k := range weights {
		values = append(values, k)
	}
	sort.Slice(values, func(i, j int) bool { return compareUnsigned(values[i], values[j]) < 0 })
	                                                                         
	                                        
	left, right := (n-1)/2, n/2
	var lo string
	for _, k := range values {
		left -= weights[k]
		right -= weights[k]
		if left < 0 && lo == "" {
			lo = k
		}
		if right < 0 {
			if k == lo {
				return k
			}
			a, _ := new(big.Int).SetString(lo, 10)
			b, _ := new(big.Int).SetString(k, 10)
			return a.Add(a, b).Rsh(a, 1).String()
		}
	}
	return "0"
}
func (l *depthLayout) rankKey(group, score string, hours int, pair string) string {
	                                                                          
	                                                                       
	buf := []byte(score)
	for i, digit := range buf {
		buf[i] = '9' - (digit - '0')
	}
	return fmt.Sprintf("%s%s/%04d%s/%02d/%s", l.rank, group, 9999-len(score), buf, 99-hours, pair)
}

func (m *MarketDepth) Sample(ctx context.Context, at time.Time, tip uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.pub.sampleMu.Lock()
	defer m.pub.sampleMu.Unlock()
	if at.Unix() < 60 || tip == 0 {
		return ErrSpotDepthTipChanged
	}
	snap, err := m.snapshot(ctx, tip)
	if err != nil {
		return err
	}
	defer snap.Close()
	generation, err := getIndexValue(snap, m.ready)
	if err != nil {
		return err
	}
	var clock depthObservations
	if err := readDepthJSON(snap, m.clock, &clock); err != nil {
		return err
	}
	minute := at.Unix() / 60
	if clock.last() >= minute {
		return nil
	}
	start := minute - depthWindowMinutes
	first := sort.Search(len(clock.Minutes), func(i int) bool { return clock.Minutes[i] >= start })
	observed := clock.Minutes[first:]
	batch := m.index.NewBatch()
	defer func() { batch.Close() }()
	previousBuild, err := getIndexValue(snap, m.building)
	if err != nil {
		return err
	}
	var chunkTouched []string
	multi := false
	defer func() {
		if multi {
			m.pub.viewMu.Lock()
			m.pub.view = nil
			m.pub.generation = ""
			m.pub.viewMu.Unlock()
		}
	}()
	visited, rankWrites := 0, 0
	flush := func(final bool) error {
		m.index.writeMu.Lock()
		defer m.index.writeMu.Unlock()
		gen, err := m.index.Get(m.ready)
		if err != nil {
			return err
		}
		if gen != generation {
			return ErrSpotDepthTipChanged
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !final && !multi {
			                                                                
			                                                                 
			                                                       
			m.pub.viewMu.Lock()
			m.pub.view = snap
			m.pub.generation = generation
			m.pub.viewMu.Unlock()
			multi = true
			if err := batch.Set(m.building, "1"); err != nil {
				return err
			}
		}
		if !final {
			for _, key := range chunkTouched {
				if err := batch.Set(m.resume+key, "1"); err != nil {
					return err
				}
			}
		}
		if err := batch.Commit(); err != nil {
			return err
		}
		chunkTouched = chunkTouched[:0]
		batch.Close()
		batch = m.index.NewBatch()
		return nil
	}
	dueKey := func(at int64, key string) string { return fmt.Sprintf("%s%020d/%s", m.due, at, key) }
	process := func(p depthPair, rec depthVersion, dirty string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		visited++
		pairPath := p.Base + "/" + p.Quote
		skey := m.series + pairPath
		previous := rec.Current
		pending := rec.At > clock.last()
		if pending {
			previous = rec.Previous
		}
		var series bookWindow
		if previous != nil {
			series = *previous
		}
		prevN := len(series.Changes)
		series.Changes = pruneDepthRuns(series.Changes, start)
		fi := sort.Search(len(series.FillMinutes), func(i int) bool { return series.FillMinutes[i] >= start })
		series.FillMinutes = series.FillMinutes[fi:]
		changed := len(series.Changes) != prevN || fi != 0
		bscore, qscore := depthMedian(series.Changes, observed, false), depthMedian(series.Changes, observed, true)
		hours := min(24, len(series.FillMinutes))                                                 
		for _, a := range []struct{ group, old, score string }{{p.Base, rec.BaseScore, bscore}, {p.Quote, rec.QuoteScore, qscore}} {
			old := a.old
			if old == "" {
				old = "0"
			}
			if old == a.score && (a.score == "0" || rec.Hours == hours) {
				continue
			}
			changed = true
			if old != "0" {
				if err := batch.Delete(m.rankKey(a.group, old, rec.Hours, p.key())); err != nil {
					return err
				}
				rankWrites++
			}
			if a.score != "0" {
				row := SpotDepthRank{Pair: p.key(), BaseToken: p.Base, QuoteToken: p.Quote, Depth: a.score, ActiveHours: hours}
				if err := setDepthJSON(batch, m.rankKey(a.group, a.score, hours, p.key()), row); err != nil {
					return err
				}
				rankWrites++
			}
		}
		if dirty != "" {
			v, err := m.sampleBook(ctx, snap, p)
			if err != nil {
				return err
			}
			base, quote := v.Base.String(), v.Quote.String()
			oldBase, oldQuote := "0", "0"
			if n := len(series.Changes); n > 0 {
				oldBase, oldQuote = series.Changes[n-1].Base, series.Changes[n-1].Quote
			}
			if base != oldBase || quote != oldQuote {
				series.Changes = append(series.Changes[:len(series.Changes):len(series.Changes)], depthRun{minute, base, quote})
				changed = true
			}
		}
		fkey := m.fill + p.key()
		fillRaw := ""
		if dirty != "" {
			var err error
			fillRaw, err = getIndexValue(snap, fkey)
			if err != nil {
				return err
			}
		}
		if fillRaw != "" {
			h, err := strconv.ParseUint(fillRaw, 10, 64)
			if err != nil {
				return err
			}
			                                                               
			                                                                   
			if h > clock.Height && clock.last() == minute-1 && minute/60 == clock.last()/60 {
				fs := append([]int64(nil), series.FillMinutes...)
				if len(fs) > 0 && fs[len(fs)-1]/60 == minute/60 {
					fs[len(fs)-1] = minute
				} else {
					fs = append(fs, minute)
				}
				series.FillMinutes = fs
				changed = true
			}
		}
		runs := series.Changes
		empty := (len(runs) == 0 || len(runs) == 1 && runs[0].Base == "0" && runs[0].Quote == "0") && len(series.FillMinutes) == 0
		var due int64
		switch {
		case empty && previous != nil:
			due = minute + 1                                                     
		case !empty:
			                                                               
			                                                                
			                                                                 
			                                               
			if len(runs) > 1 || len(runs) == 1 && (len(observed) == 0 || runs[0].At > observed[0]) {
				last := runs[len(runs)-1].At
				current := len(observed) - sort.Search(len(observed), func(i int) bool { return observed[i] >= last })
				if current*2 > len(observed) {
					                                                          
					                                                           
					                                                             
					due = last + depthWindowMinutes
					if due <= minute {
						due = 0
					}
				} else {
					due = minute + 1
				}
			}
			if len(series.FillMinutes) > 0 {
				expiry := series.FillMinutes[0] + depthWindowMinutes + 1
				if series.FillMinutes[len(series.FillMinutes)-1] == minute {
					expiry = minute + 1
				}
				if due == 0 || expiry < due {
					due = expiry
				}
			}
		}
		                                                                
		                                                                 
		                                            
		if due == minute+1 && rec.Due != 0 && rec.Due <= minute {
			due = rec.Due
		}
		if due != rec.Due {
			changed = true
			if rec.Due != 0 {
				if err := batch.Delete(dueKey(rec.Due, pairPath)); err != nil {
					return err
				}
			}
			if due != 0 {
				if err := batch.Set(dueKey(due, pairPath), "1"); err != nil {
					return err
				}
			}
		}
		if !changed && !pending && !(empty && previous == nil && rec.At != 0) {
			return nil
		}
		var err error
		switch {
		case empty && previous == nil:
			err = batch.Delete(skey)
		case empty:
			err = setDepthJSON(batch, skey, depthVersion{At: minute, Previous: previous, Due: due})
		default:
			err = setDepthJSON(batch, skey, depthVersion{At: minute, Current: &series, Previous: previous, Due: due, BaseScore: bscore, QuoteScore: qscore, Hours: hours})
		}
		if err != nil {
			return err
		}
		chunkTouched = append(chunkTouched, pairPath)
		return nil
	}
	                                                                     
	                                                                       
	visit := func(key, dirty string, rec depthVersion) error {
		base, quote, ok := strings.Cut(key, "/")
		if !ok {
			return fmt.Errorf("invalid market key")
		}
		if err := process(depthPair{base, quote}, rec, dirty); err != nil {
			return err
		}
		if batch.batch.Len() >= 1<<20 {
			return flush(false)
		}
		return nil
	}
	di, err := snap.NewIter(&pebble.IterOptions{LowerBound: []byte(m.dirty), UpperBound: prefixUpperBound([]byte(m.dirty))})
	if err != nil {
		return err
	}
	defer di.Close()
	for ok := di.First(); ok; ok = di.Next() {
		k := string(di.Key()[len(m.dirty):])
		var rec depthVersion
		if err := readDepthJSON(snap, m.series+k, &rec); err != nil {
			return err
		}
		if err := visit(k, string(di.Value()), rec); err != nil {
			return err
		}
	}
	if err := di.Error(); err != nil {
		return err
	}
	dueUpper := []byte(dueKey(minute+1, ""))
	scan := func(prefix string, upper []byte, resume bool) error {
		it, err := snap.NewIter(&pebble.IterOptions{LowerBound: []byte(prefix), UpperBound: upper})
		if err != nil {
			return err
		}
		defer it.Close()
		for ok := it.First(); ok; ok = it.Next() {
			if err := ctx.Err(); err != nil {
				return err
			}
			k := string(it.Key()[len(prefix):])
			if !resume {
				_, key, ok := strings.Cut(k, "/")
				if !ok {
					return fmt.Errorf("invalid depth schedule")
				}
				k = key
			}
			dirty, err := getIndexValue(snap, m.dirty+k)
			if err != nil {
				return err
			}
			if dirty != "" {
				continue
			}
			var rec depthVersion
			if err := readDepthJSON(snap, m.series+k, &rec); err != nil {
				return err
			}
			if resume && rec.Due != 0 && rec.Due <= minute {
				continue
			}
			if err := visit(k, "", rec); err != nil {
				return err
			}
		}
		return it.Error()
	}
	if err := scan(m.due, dueUpper, false); err != nil {
		return err
	}
	if previousBuild != "" {
		if err := scan(m.resume, prefixUpperBound([]byte(m.resume)), true); err != nil {
			return err
		}
	}
	if multi || previousBuild != "" {
		if err := batch.Delete(m.building); err != nil {
			return err
		}
		if err := batch.batch.DeleteRange([]byte(m.resume), prefixUpperBound([]byte(m.resume)), nil); err != nil {
			return err
		}
	}

	clock.Minutes = append(observed, minute)
	clock.Height = tip
	if err := setDepthJSON(batch, m.published, depthPublication{Minute: minute, Height: tip, Samples: len(observed), MarketsVisited: visited, RankWrites: rankWrites}); err != nil {
		return err
	}
	if err := setDepthJSON(batch, m.clock, &clock); err != nil {
		return err
	}
	if err := flush(true); err != nil {
		return err
	}
	                                                                      
	                                                                 
	pending := make(map[string]string, 256)
	clear := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		m.index.writeMu.Lock()
		defer m.index.writeMu.Unlock()
		gen, err := m.index.Get(m.ready)
		if err != nil {
			return err
		}
		if gen != generation {
			return ErrSpotDepthTipChanged
		}
		keys := make([]string, 0, len(pending))
		for k := range pending {
			keys = append(keys, k)
		}
		b := m.index.NewBatch()
		defer b.Close()
		if err := walkExact(m.index.db, keys, func(k string, v []byte) error {
			if string(v) == pending[k] {
				return b.Delete(k)
			}
			return nil
		}); err != nil {
			return err
		}
		if err := b.Commit(); err != nil {
			return err
		}
		for k := range pending {
			delete(pending, k)
		}
		return nil
	}
	for ok := di.First(); ok; ok = di.Next() {
		k := string(di.Key())
		pending[k] = string(di.Value())
		key := m.fill + strings.Replace(strings.TrimPrefix(k, m.dirty), "/", "_", 1)
		v, err := getIndexValue(snap, key)
		if err != nil {
			return err
		}
		if v != "" {
			pending[key] = v
		}
		if len(pending) >= 256 {
			if err := clear(); err != nil {
				return err
			}
		}
	}
	if err := di.Error(); err != nil {
		return err
	}
	if len(pending) > 0 {
		return clear()
	}
	return nil
}

func (m *MarketDepth) readCoverage(r pebble.Reader) (SpotDepthStatus, error) {
	var out SpotDepthStatus
	ready, err := getIndexValue(r, m.ready)
	if err != nil || ready == "" {
		return out, err
	}
	out.CompleteBook = true
	if building, err := getIndexValue(r, m.building); err != nil || building != "" {
		return out, err
	}
	                                                                    
	                                                                        
	var publication depthPublication
	if err := readDepthJSON(r, m.published, &publication); err != nil {
		return out, err
	}
	if publication.Minute > 0 {
		out.Height = publication.Height
		out.AsOf = time.Unix(publication.Minute*60, 0).UTC()
		out.Samples = publication.Samples
		out.marketsVisited = publication.MarketsVisited
		out.rankWrites = publication.RankWrites
	}
	return out, nil
}

                                                                          
                                                                         
func (m *MarketDepth) publishedReader() (pebble.Reader, func()) {
	m.pub.viewMu.RLock()
	if saved := m.pub.view; saved != nil {
		                                                               
		                                                                    
		if gen, err := m.index.Get(m.ready); err == nil && gen == m.pub.generation {
			return saved, m.pub.viewMu.RUnlock
		}
	}
	r := m.index.db.NewSnapshot()
	m.pub.viewMu.RUnlock()
	return r, func() { r.Close() }
}

func (m *MarketDepth) Coverage(ctx context.Context, now time.Time) (SpotDepthStatus, error) {
	if err := ctx.Err(); err != nil {
		return SpotDepthStatus{}, err
	}
	s, close := m.publishedReader()
	defer close()
	return m.readCoverage(s)
}
func (m *MarketDepth) Ranking(ctx context.Context, now time.Time, group string, limit int) ([]SpotDepthRank, SpotDepthStatus, error) {
	if limit < 1 || limit > 100 || group == "" || strings.ContainsAny(group, "/\x00") {
		return nil, SpotDepthStatus{}, fmt.Errorf("invalid depth query")
	}
	s, close := m.publishedReader()
	defer close()
	st, err := m.readCoverage(s)
	if err != nil {
		return nil, st, err
	}
	if !st.CompleteBook {
		return nil, st, ErrSpotDepthBaseline
	}
	rows := make([]SpotDepthRank, 0, limit)
	if st.Samples == 0 || now.Unix()/60-st.AsOf.Unix()/60 > 1 || now.Before(st.AsOf) {
		return rows, st, nil
	}
	pfx := []byte(m.rank + group + "/")
	it, err := s.NewIter(&pebble.IterOptions{LowerBound: pfx, UpperBound: prefixUpperBound(pfx)})
	if err != nil {
		return nil, st, err
	}
	defer it.Close()
	for ok := it.First(); ok && len(rows) < limit; ok = it.Next() {
		if err := ctx.Err(); err != nil {
			return nil, st, err
		}
		var row SpotDepthRank
		if err := json.Unmarshal(it.Value(), &row); err != nil {
			return nil, st, err
		}
		rows = append(rows, row)
	}
	return rows, st, it.Error()
}

                                                                              
func (m *MarketDepth) FirstRankedGroup(ctx context.Context, preferred []string) (string, error) {
	if len(preferred) > 256 {
		return "", fmt.Errorf("too many asset groups")
	}
	r, close := m.publishedReader()
	defer close()
	now := time.Now()
	st, err := m.readCoverage(r)
	if err != nil {
		return "", err
	}
	if !st.CompleteBook || st.Samples == 0 || now.Before(st.AsOf) || now.Unix()/60-st.AsOf.Unix()/60 > 1 {
		return "", nil
	}
	it, err := r.NewIter(nil)
	if err != nil {
		return "", err
	}
	defer it.Close()
	for _, g := range preferred {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if g == "" || strings.ContainsAny(g, "/\x00") {
			continue
		}
		p := m.rank + g + "/"
		if it.SeekGE([]byte(p)) && strings.HasPrefix(string(it.Key()), p) {
			return g, nil
		}
	}
	return "", it.Error()
}
