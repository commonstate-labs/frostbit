                                                                           
                                                                           
package queryevents

const ReceiptPrefix = "explorer_receipt_v1/"
const StateEventPrefix = "explorer_state_event_v1/"

                                                                                                   
const SpotMarketFillPrefix = "explorer_spot_market_fill_v1/"

                                                                                   
const FutureMarketFillPrefix = "explorer_future_market_fill_v1/"

type Receipt struct {
	TxID   string `json:"tx_id"`
	Index  int    `json:"index"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
	Fee    string `json:"fee,omitempty"`
}

type Event struct {
	Owner  string `json:"owner"`
	Kind   string `json:"kind"`
	Height uint64 `json:"height"`
	TxID   string `json:"tx_id,omitempty"`
	Amount string `json:"amount,omitempty"`
	Token  string `json:"token,omitempty"`
	Ref    string `json:"ref,omitempty"`
	Note   string `json:"note,omitempty"`
}
