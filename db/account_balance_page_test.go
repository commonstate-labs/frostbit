package db

import (
	"testing"

	"dex/pb"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestAccountBalancePageLegacyPadding(t *testing.T) {
	for _, balance := range []*pb.TokenBalance{{}, {Balance: "12"}} {
		original := &pb.TokenBalanceRecord{Balance: balance}
		data, err := proto.Marshal(original)
		require.NoError(t, err)
		var decoded pb.TokenBalanceRecord
		require.NoError(t, decodePageBalance(append(data, 0, 0, 0), &decoded))
		require.True(t, proto.Equal(original, &decoded))
		require.Error(t, decodePageBalance(append(data, 0, 0xff, 0), &decoded))
	}
}
