package txpool

import (
	"testing"

	"dex/assetid"
	"dex/pb"
	"dex/utils"

	"google.golang.org/protobuf/proto"
)

func TestMarketPreviewTicketBindsToAdmittedSubmission(t *testing.T) {
	p := newAdmissionPool(t, nil, "")
	owner := utils.GenerateTestIdentity(41121)
	setAdmissionAccount(t, p, owner.Address, 0, "100000")
	order := signAdmissionTx(t, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
		Base: &pb.BaseMessage{Nonce: 1, Fee: "1000"}, Op: pb.OrderOp_ADD,
		BaseToken: assetid.FB, QuoteToken: assetid.ETHDAI, Side: pb.OrderSide_BUY, Amount: "100000000", Price: "100000000",
	}}}, owner)
	if err := p.StoreAnyTx(order); err != nil {
		t.Fatal(err)
	}
	if p.ClaimMarketPreview(proto.Clone(order).(*pb.AnyTx)) != "" {
		t.Fatal("duplicate submission claimed the preview")
	}
	ticket := p.ClaimMarketPreview(order)
	if len(ticket) != 32 || p.ClaimMarketPreview(order) != "" {
		t.Fatal("ticket must be issued only once")
	}
	seq := p.MarketRevision()
	other := admissionTransfer(t, owner, 0, "1")
	if err := p.StoreAnyTx(other); err != nil {
		t.Fatal(err)
	}
	txs, tickets, rev, ok := p.MarketCandidates()
	if !ok || len(txs) != 2 || len(tickets) != 1 || tickets[order.GetTxId()] != ticket || rev <= seq || p.ClaimMarketPreview(other) != "" {
		t.Fatal("nonce dependency missing from the preview or granted a ticket")
	}
	p.RemoveAnyTx(order.GetTxId())
	if txs, tickets, after, ok := p.MarketCandidates(); !ok || len(txs)+len(tickets) != 0 || after <= rev || p.PendingLen() != 1 {
		t.Fatal("market preview survived eviction or modified unrelated transactions")
	}
}
