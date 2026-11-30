package handlers

import (
	"dex/interfaces"
	"dex/keys"
	"dex/pb"
	"encoding/json"
	"fmt"
	"google.golang.org/protobuf/proto"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"testing"
)

func TestTokenMetadataListPaginationBounded(t *testing.T) {
	for _, n := range []int{255, 256, 257, 5000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			rows := make([]interfaces.KVPair, n)
			metadata := &pb.TokenMetadata{Version: 1, Name: "Shared name", Symbol: "SAME", Decimals: proto.Uint32(0), IconUri: "https://example.com/a", IconSha256: make([]byte, 32)}
			for i := range rows {
				id := fmt.Sprintf("metadata-%06d", i)
				raw, err := proto.Marshal(&pb.Token{Address: id, Metadata: metadata})
				if err != nil {
					t.Fatal(err)
				}
				rows[i] = interfaces.KVPair{Key: keys.KeyToken(id), Value: raw}
			}
			calls, read, seen := 0, 0, 0
			scan := func(prefix, start string, limit int, reverse bool) ([]interfaces.KVPair, error) {
				calls++
				if prefix != keys.KeyTokenPrefix() || reverse || limit != 258 {
					t.Fatal("unbounded scan")
				}
				begin := sort.Search(len(rows), func(i int) bool { return rows[i].Key > start })
				end := min(begin+limit, len(rows))
				read += end - begin
				return rows[begin:end], nil
			}
			cursor := ""
			for {
				rec := httptest.NewRecorder()
				handleListTokensPageWithScan(rec, httptest.NewRequest(http.MethodGet, "/listtokens?limit=256&cursor="+url.QueryEscape(cursor), nil), scan)
				if rec.Code != 200 {
					t.Fatalf("%d %s", rec.Code, rec.Body.String())
				}
				var page tokenPageResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
					t.Fatal(err)
				}
				for _, token := range page.Tokens {
					if !proto.Equal(token.Metadata, metadata) {
						t.Fatalf("lost metadata %s", token.Address)
					}
				}
				seen += len(page.Tokens)
				if page.NextCursor == "" {
					break
				}
				if page.NextCursor <= cursor {
					t.Fatal("nonmonotonic cursor")
				}
				cursor = page.NextCursor
			}
			if seen != n || calls != (n+255)/256 || read > n+2*calls {
				t.Fatalf("N=%d seen=%d calls=%d read=%d", n, seen, calls, read)
			}
			t.Logf("N=%d pages=%d readKeys=%d; no point reads", n, calls, read)
		})
	}
}
