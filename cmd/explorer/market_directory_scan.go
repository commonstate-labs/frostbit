package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"dex/assetid"
)

                                                                        
                                                                                
const spotSearchScanPages = 2

type marketScanPosition struct {
	tier     int
	upstream string
	after    string
}

func decodeMarketSearchCursor(prefix, cursor string) (marketScanPosition, bool, error) {
	var pos marketScanPosition
	if cursor == "" {
		return pos, false, nil
	}
	raw, ok := strings.CutPrefix(cursor, prefix)
	if !ok {
		return pos, false, errors.New("invalid market search cursor")
	}
	raw, stream := strings.CutPrefix(raw, "s")
	if len(raw) < 2 || (raw[0] != '0' && raw[0] != '1') || raw[1] != ':' {
		return pos, false, errors.New("invalid market search cursor")
	}
	pos.tier = int(raw[0] - '0')
	pos.after = raw[2:]
	if stream {
		up, after, ok := strings.Cut(pos.after, ":")
		b, err := base64.RawURLEncoding.DecodeString(up)
		if !ok || err != nil || len(b) > spotNodeCursorMaxBytes {
			return pos, false, errors.New("invalid market search continuation")
		}
		pos.upstream, pos.after = string(b), after
	}
	if pos.after != "" || !stream {
		left, right, ok := strings.Cut(pos.after, "_")
		if !ok || !assetid.Valid(left) || !assetid.Valid(right) || left == right {
			return pos, false, errors.New("invalid market search cursor")
		}
	}
	return pos, stream, nil
}

func (pos marketScanPosition) encode(prefix string) string {
	return fmt.Sprintf("%ss%d:%s:%s", prefix, pos.tier, base64.RawURLEncoding.EncodeToString([]byte(pos.upstream)), pos.after)
}

                                                                             
                                                                          
func spotSearchTierRange(key string, listed map[string]spotListedAsset) (int, int) {
	if id, ok := strings.CutPrefix(key, "id:"); ok {
		if _, ok := listed[id]; ok {
			return 0, 0
		}
		return 1, 1
	}
	if ids, ok := strings.CutPrefix(key, "ids:"); ok {
		a, b, _ := strings.Cut(ids, "/")
		if listed[a].AssetID != "" && listed[b].AssetID != "" {
			return 0, 0
		}
		return 1, 1
	}
	if len(listed) == 0 || len(listed) == 1 && (key == "" || strings.HasPrefix(key, "pair:")) {
		return 1, 1
	}
	return 0, 1
}

func (s *server) scanMarketResults(ctx context.Context, source marketDirectorySource, key string, pos marketScanPosition, limit int) (spotSearchResult, error) {
	result := spotSearchResult{Pairs: []tradingPairInfo{}, Tokens: []tradingPairToken{}}
	listed := s.directoryWhitelist()
	first, last := spotSearchTierRange(key, listed)
	pos.tier = max(first, pos.tier)
	prefix := source.pagePrefix(key)
	seen := map[string]bool{}
	for scan := 0; scan < spotSearchScanPages && pos.tier <= last; scan++ {
		started := time.Now()
		page, err := s.fetchMarketPage(ctx, source, pos.upstream)
		if err != nil {
			if scan > 0 && errors.Is(err, context.DeadlineExceeded) {
				break
			}
			return result, err
		}
		tokens, err := s.marketPageTokens(ctx, source.node, page)
		if err != nil {
			return result, err
		}
		                                                                      
		                                                                          
		const chunkSize = 64
		for start := 0; start < len(page.Markets); start += chunkSize {
			if start != 0 && page.Markets[start-1].Pair >= page.Markets[start].Pair {
				return result, errors.New("market directory is not strictly ordered")
			}
			local := &spotMarketDirectory{terms: make(map[string]*marketPostings), assets: make(map[string]*marketSearchAsset), matchOnly: &key}
			for _, pair := range page.Markets[start:min(start+chunkSize, len(page.Markets))] {
				if err := local.add(pair, tokens, listed); err != nil {
					return result, err
				}
			}
			p := local.terms[key]
			if p == nil {
				continue
			}
			for _, idx := range p[pos.tier] {
				pair := local.pairs[idx]
				if pair.Pair <= pos.after {
					continue
				}
				if len(result.Pairs) == limit {
					result.NextCursor = pos.encode(prefix)
					return result, nil
				}
				result.Pairs = append(result.Pairs, pair)
				for _, id := range []string{pair.BaseToken, pair.QuoteToken} {
					if !seen[id] {
						seen[id] = true
						result.Tokens = append(result.Tokens, tokenWithIconURL(source.publicIconNode(), local.assets[id].token))
					}
				}
				pos.after = pair.Pair
			}
		}
		if page.NextCursor != "" {
			pos.upstream = page.NextCursor
		} else {
			pos = marketScanPosition{tier: pos.tier + 1}
		}
		deadline, limited := ctx.Deadline()
		if len(result.Pairs) == limit || limited && time.Until(deadline) <= time.Since(started) {
			break
		}
	}
	if pos.tier <= last {
		result.NextCursor = pos.encode(prefix)
	}
	return result, nil
}
