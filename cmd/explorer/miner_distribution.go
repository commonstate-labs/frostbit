package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"net/url"
	"time"

	"dex/minerlifecycle"
)

const (
	minerDistributionTTL      = 3 * time.Minute
	minerDistributionCooldown = 10 * time.Second
	minerDistributionTimeout  = 8 * time.Second
	minerDistributionMaxPages = 64
	minerDistributionMaxBytes = 1 << 20
)

type minerDistribution struct {
	ObservedHeight string           `json:"observed_height"`
	Total          int              `json:"total"`
	Unknown        int              `json:"unknown"`
	Countries      map[string]int   `json:"countries"`
	Cities         []minerCityCount `json:"cities,omitempty"`
}

type minerCityCount struct {
	minerIPLocation
	Count int `json:"count"`
}

                                                               
                                                                                          
func (s *server) buildMinerDistribution(ctx context.Context, node string) []byte {
	var chainID, source, blockID, cursor, after string
	d := minerDistribution{Countries: make(map[string]int)}
	addresses := make(map[string]struct{})
	locations := make(map[netip.Addr]minerIPLocation)
	cityIndex := make(map[minerIPLocation]int)
	for i := 0; i < minerDistributionMaxPages; i++ {
		if ctx.Err() != nil {
			return nil
		}
		page, err := s.fetchMinerListPage(ctx, node, cursor, s.timeoutOrDefault(), false)
		if err != nil {
			return nil
		}
		if !page.Consistent || page.Error != "" || page.State != "all" || page.ScanTruncated == nil || *page.ScanTruncated ||
			page.HasMore == nil || *page.HasMore != (page.NextCursor != "") || page.Items == nil || len(page.Items) > minerlifecycle.MaxListLimit ||
			(page.Network != nil && page.Network.ProcessedHeight != page.ObservedHeight) {
			return nil
		}
		if i == 0 {
			if !isPositiveUint64Decimal(page.ChainID) || !isPositiveUint64Decimal(page.ObservedHeight) || page.ObservedBlockID == "" {
				return nil
			}
			chainID, source, blockID, d.ObservedHeight = page.ChainID, page.NodeAddress, page.ObservedBlockID, page.ObservedHeight
		} else if page.ChainID != chainID || page.NodeAddress != source || page.ObservedBlockID != blockID || page.ObservedHeight != d.ObservedHeight || len(page.Items) == 0 {
			return nil
		}
		if *page.HasMore {
			next, err := minerlifecycle.DecodeListCursor("all", page.NextCursor)
			if len(page.Items) == 0 || err != nil || next <= after {
				return nil
			}
			cursor, after = page.NextCursor, next
		}
		for _, item := range page.Items {
			if !minerlifecycle.ValidAddress(item.Address) || (item.State != "active" && item.State != "probation" && item.State != "exiting") {
				return nil
			}
			if _, duplicate := addresses[item.Address]; duplicate {
				return nil
			}
			addresses[item.Address] = struct{}{}
			d.Total++
			ip, ok := minerEndpointIP(item.Endpoint)
			if !ok {
				d.Unknown++
				continue
			}
			loc, seen := locations[ip]
			if !seen {
				loc, err = s.minerLocations.Lookup(ip)
				if err != nil {
					return nil
				}
				locations[ip] = loc
			}
			if loc.CountryCode == "" {
				d.Unknown++
				continue
			}
			d.Countries[loc.CountryCode]++
			if loc.City != "" {
				idx, found := cityIndex[loc]
				if !found {
					idx = len(d.Cities)
					cityIndex[loc] = idx
					d.Cities = append(d.Cities, minerCityCount{minerIPLocation: loc})
				}
				d.Cities[idx].Count++
			}
		}
		if !*page.HasMore {
			raw, _ := json.Marshal(d)
			if len(raw) > minerDistributionMaxBytes {
				                                                                                      
				d.Cities = nil
				raw, _ = json.Marshal(d)
			}
			return raw
		}
	}
	return nil
}

func (s *server) handleMinerDistribution(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) > 1 || (len(q) == 1 && len(q["node"]) != 1) {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "unsupported or duplicate query parameter"})
		return
	}
	node, ok := s.resolveNode(q.Get("node"))
	if !ok {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "configured node is required"})
		return
	}
	if s.minerLocations == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": "miner location database unavailable"})
		return
	}
	raw, err := s.minerLocations.distributions.GetOrLoadWithTTL(r.Context(), node, func(context.Context) ([]byte, int64, time.Duration, error) {
		ctx, cancel := context.WithTimeout(s.summaryFillBaseCtx(), minerDistributionTimeout)
		defer cancel()
		body := s.buildMinerDistribution(ctx, node)
		if body == nil {
			                                                            
			return nil, 1, minerDistributionCooldown, nil
		}
		return body, int64(len(body)), minerDistributionTTL, nil
	})
	if err != nil || len(raw) == 0 {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": "complete miner distribution unavailable, retry shortly"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}
