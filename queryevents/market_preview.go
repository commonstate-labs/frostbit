package queryevents

import "strings"

                                                                            
                                                                           
                                                           
type MarketPreview struct {
	Height   uint64                  `json:"base_height"`
	BlockID  string                  `json:"base_hash"`
	Revision uint64                  `json:"pool_seq"`
	Books    []PreviewBook           `json:"books,omitempty"`
	Orders   map[string]PreviewOrder `json:"orders,omitempty"`
}

const (
	PreviewDepth       = 50
	MaxPreviewMarkets  = 16
	MaxPreviewBytes    = 2 << 20
	MarketPreviewEvent = "txpool.market"
	PreviewHeader      = "X-DEX-Market-Preview"
)

type PreviewMarket struct {
	Pair   string `json:"pair"`
	Future bool   `json:"future"`
}

func (m PreviewMarket) Valid() bool {
	return len(m.Pair) >= 3 && len(m.Pair) <= 192 && strings.Contains(m.Pair, "_") &&
		!strings.ContainsAny(m.Pair, " \n\r\t\x00/?#")
}

func ValidPreviewMarkets(markets []PreviewMarket) bool {
	if len(markets) == 0 || len(markets) > MaxPreviewMarkets {
		return false
	}
	seen := make(map[PreviewMarket]bool, len(markets))
	for _, market := range markets {
		if !market.Valid() || seen[market] {
			return false
		}
		seen[market] = true
	}
	return true
}

type PreviewLevel struct {
	Price  string `json:"price"`
	Amount string `json:"amount"`
}

type PreviewBook struct {
	PreviewMarket
	Bids  []PreviewLevel `json:"bids"`
	Asks  []PreviewLevel `json:"asks"`
	Fills []PreviewLevel `json:"fills,omitempty"`
}

type PreviewOrder struct {
	PreviewMarket
	TxID        string            `json:"tx_id"`
	Filled      string            `json:"filled"`
	Remaining   string            `json:"remaining,omitempty"`
	Average     string            `json:"average"`
	Fee         string            `json:"fee,omitempty"`
	FeeToken    string            `json:"fee_token,omitempty"`
	Market      bool              `json:"market"`
	Cancel      bool              `json:"cancel"`
	Rebate      string            `json:"rebate,omitempty"`
	RebateToken string            `json:"rebate_token,omitempty"`
	Session     bool              `json:"session,omitempty"`
	Available   map[string]string `json:"available,omitempty"`
	Positions   []PreviewPosition `json:"positions,omitempty"`
	ReduceOnly  bool              `json:"reduce_only,omitempty"`
}

type PreviewPosition struct {
	Side       int32  `json:"side"`
	Quantity   string `json:"quantity"`
	EntryPrice string `json:"entry_price"`
	Margin     string `json:"margin"`
}
