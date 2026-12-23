package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"dex/assetid"
	"dex/cmd/explorer/indexdb"
)

const spotDepthWindowMinutes = 24 * 60

type spotHotPair struct {
	tradingPairInfo
	DepthRaw      string `json:"depth_raw"`
	SampleMinutes int    `json:"sample_minutes"`
	ActiveHours   int    `json:"active_hours,omitempty"`
}

type spotHotPage struct {
	Assets        []spotListedAsset  `json:"assets"`
	Unit          *spotListedAsset   `json:"unit,omitempty"`
	Group         string             `json:"group"`
	Pairs         []spotHotPair      `json:"pairs"`
	Tokens        []tradingPairToken `json:"tokens"`
	WindowMinutes int                `json:"window_minutes"`
	BandPercent   int                `json:"band_percent"`
	AsOf          int64              `json:"as_of"`
	SampleMinutes int                `json:"sample_minutes"`
	Coverage      string             `json:"coverage"`
}

func (s *server) handleSpotMarketHot(w http.ResponseWriter, r *http.Request) {
	s.handleMarketHot(w, r, (*indexdb.IndexDB).SpotDepth, false)
}

func (s *server) handleFutureMarketHot(w http.ResponseWriter, r *http.Request) {
	s.handleMarketHot(w, r, (*indexdb.IndexDB).FutureDepth, true)
}

func (s *server) handleMarketHot(w http.ResponseWriter, r *http.Request, selectDepth func(*indexdb.IndexDB) *indexdb.MarketDepth, isFuture bool) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "GET required", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	rawNode := q.Get("node")
	node := s.pickNode(rawNode)
	if node == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "unknown node"})
		return
	}
	iconNode := tokenIconNodeParam(rawNode, node)
	limit := 20
	if arg := q.Get("limit"); arg != "" {
		n, err := strconv.Atoi(arg)
		if err != nil || n < 1 || n > hotTradingPairLimit {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "limit must be 1..100"})
			return
		}
		limit = n
	}

	var depth *indexdb.MarketDepth
	if s.indexDB != nil {
		depth = selectDepth(s.indexDB)
	}
	now := time.Now()
	page := spotHotPage{
		Assets: s.spotAssetWhitelist(), Group: q.Get("group"), Pairs: []spotHotPair{}, Tokens: []tradingPairToken{},
		WindowMinutes: spotDepthWindowMinutes, BandPercent: 5, Coverage: "unavailable",
	}
	personalUnit := q.Get("asset_id")
	if personalUnit != "" {
		if page.Group != "" || !assetid.Valid(personalUnit) {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "specify one exact asset_id or one listed group"})
			return
		}
		page.Group = personalUnit
	}
	if page.Group == "" && len(page.Assets) != 0 {
		page.Group = page.Assets[0].AssetID
		if isFuture {
			for _, a := range page.Assets {
				if a.AssetID == assetid.ETHDAI {
					page.Group = a.AssetID
					break
				}
			}
		}
		if depth != nil {
			ids := make([]string, 0, len(page.Assets))
			for _, a := range page.Assets {
				ids = append(ids, a.AssetID)
			}
			active, err := depth.FirstRankedGroup(r.Context(), ids)
			if err != nil {
				writeReadModelError(w, err)
				return
			}
			if active != "" {
				page.Group = active
			}
		}
	}
	if page.Group == "" {
		writeJSON(w, page)
		return
	}
	for i := range page.Assets {
		if page.Group == page.Assets[i].AssetID {
			page.Unit = &page.Assets[i]
			break
		}
	}
	if page.Unit == nil && personalUnit == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "unknown market depth group"})
		return
	}
	var rows []indexdb.SpotDepthRank
	var status indexdb.SpotDepthStatus
	if depth != nil {
		var err error
		rows, status, err = depth.Ranking(r.Context(), now, page.Group, limit)
		if err != nil && !errors.Is(err, indexdb.ErrSpotDepthBaseline) {
			writeReadModelError(w, err)
			return
		}
	}
	if !status.AsOf.IsZero() {
		page.AsOf = status.AsOf.Unix()
	}
	samples := status.Samples
	page.SampleMinutes = samples
	switch {
	case status.AsOf.IsZero() || now.Before(status.AsOf) || now.Truncate(time.Minute).Sub(status.AsOf) > time.Minute:
		page.Coverage = "unavailable"
	case samples == spotDepthWindowMinutes:
		page.Coverage = "full"
	case samples > 0:
		page.Coverage = "partial"
	}
	identities := make([]tradingPairInfo, 0, len(rows))
	for _, row := range rows {
		pair := tradingPairInfo{Pair: row.Pair, BaseToken: row.BaseToken, QuoteToken: row.QuoteToken}
		identities = append(identities, pair)
		page.Pairs = append(page.Pairs, spotHotPair{tradingPairInfo: pair, DepthRaw: row.Depth, SampleMinutes: samples, ActiveHours: row.ActiveHours})
	}
	if len(rows) > 0 || page.Unit == nil {
		assets := tokensReferencedByPairs(nil, identities)
		ids := make([]string, 0, len(assets)+1)
		oracleCodes := make([]string, 0)
		for _, token := range assets {
			if assetid.Valid(token.Address) {
				ids = append(ids, token.Address)
			} else if isOracleBaseCode(token.Address) {
				oracleCodes = append(oracleCodes, token.Address)
			}
		}
		if len(ids) == 0 && personalUnit != "" {
			ids = append(ids, personalUnit)
		}
		var directory *tradingTokenDirectory
		if len(ids) > 0 {
			var err error
			directory, err = s.spotDepthTokens(r.Context(), node, ids)
			if err != nil {
				writeJSONStatus(w, tradingTokenDirectoryStatus(err), map[string]string{"error": err.Error()})
				return
			}
		} else {
			directory = newTradingTokenDirectory()
		}
		for _, code := range oracleCodes {
			_ = directory.add(oracleBaseToken(code))
		}
		if page.Unit == nil {
			token, ok := directory.byAddress[personalUnit]
			if !ok {
				writeJSONStatus(w, http.StatusNotFound, map[string]string{"error": "unknown asset_id"})
				return
			}
			unit := &spotListedAsset{AssetID: personalUnit, Label: personalUnit, Source: token.NativeChain}
			if token.Metadata != nil {
				if token.Metadata.Symbol != "" {
					unit.Label = token.Metadata.Symbol
				}
				unit.Decimals = token.Metadata.Decimals
			}
			page.Unit = unit
		}
		page.Tokens = tokensReferencedByPairs(directory, identities)
		for i := range page.Tokens {
			page.Tokens[i] = tokenWithIconURL(iconNode, page.Tokens[i])
		}
	}
	writeJSON(w, page)
}

                                                                                
                                                                           
func (s *server) spotDepthTokens(ctx context.Context, node string, ids []string) (*tradingTokenDirectory, error) {
	if cached, ok := s.ensureTradingTokenDirectoryCache().Get(node); ok {
		complete := true
		for _, id := range ids {
			if _, found := cached.byAddress[id]; !found {
				complete = false
				break
			}
		}
		if complete {
			return cached, nil
		}
	}
	var raw json.RawMessage
	                                                                         
	params := url.Values{"addresses": {strings.Join(ids, ",")}, "limit": {"1"}}
	if err := s.readWalletWitnessNodeJSON(ctx, node, "/listtokens", params, &raw); err != nil {
		return nil, err
	}
	var batch struct {
		Exact  bool               `json:"exact"`
		Tokens []tradingPairToken `json:"tokens"`
	}
	if len(raw) == 0 {
		return nil, errors.New("empty token response")
	}
	if raw[0] == '{' {
		if err := json.Unmarshal(raw, &batch); err != nil {
			return nil, err
		}
	}
	if !batch.Exact {
		return s.getTradingTokenDirectory(ctx, node)
	}
	requested := make(map[string]bool, len(ids))
	for _, id := range ids {
		requested[id] = true
	}
	directory := newTradingTokenDirectory()
	for _, token := range batch.Tokens {
		if !requested[token.Address] {
			return nil, fmt.Errorf("unexpected token %q in exact lookup", token.Address)
		}
		if err := directory.add(token); err != nil {
			return nil, err
		}
	}
	return directory, nil
}

                                                                               
                                                                             
func (s *server) marketDepthObserver() func(context.Context, time.Time) (bool, error) {
	books := [...]*indexdb.MarketDepth{s.indexDB.SpotDepth(), s.indexDB.FutureDepth()}
	var sampled [len(books)]time.Time
	return func(ctx context.Context, at time.Time) (bool, error) {
		node := s.pickNode(s.syncer.GetNode())
		if node == "" {
			return false, nil
		}
		height, err := s.fetchHeight(ctx, node)
		if err != nil {
			return false, err
		}
		if height.IsSyncing || height.IsSnapshotSync || height.LastAcceptedHeight == 0 {
			return false, nil
		}
		indexed, err := s.indexDB.GetSyncHeight()
		if err != nil || indexed != height.LastAcceptedHeight {
			return false, err
		}
		minute := at.Truncate(time.Minute)
		var observationErr error
		complete := true
		for i, book := range books {
			if sampled[i].Equal(minute) {
				continue
			}
			if !time.Now().Truncate(time.Minute).Equal(minute) {
				return false, observationErr
			}
			err := book.Sample(ctx, at, indexed)
			if err == nil {
				sampled[i] = minute
				continue
			}
			complete = false
			if !errors.Is(err, indexdb.ErrSpotDepthTipChanged) && !errors.Is(err, indexdb.ErrSpotDepthBaseline) {
				observationErr = errors.Join(observationErr, err)
			}
		}
		return complete, observationErr
	}
}

func startMarketDepthSampler(parent context.Context, observe func(context.Context, time.Time) (bool, error)) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		var sampled, reported time.Time
		for {
			now := time.Now()
			minute := now.Truncate(time.Minute)
			if !sampled.Equal(minute) {
				ok, err := observe(ctx, now)
				if ok {
					sampled = minute
				} else if err != nil && ctx.Err() == nil && !reported.Equal(minute) {
					log.Printf("Explorer market depth observation: %v", err)
					reported = minute
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}
