package db

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/rent"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

const MaxAccountBalancePageSize = 256

var ErrAccountBalancePageQuery = errors.New("invalid account balance page query")

func validBalancePageAsset(id string) bool {
	return id != "" && len(id) <= 256 && utf8.ValidString(id) &&
		strings.IndexFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
}

                                                                                
                                                                                  
func ValidAccountBalancePageEntry(asset string, b *pb.TokenBalance) bool {
	if !validBalancePageAsset(asset) || b == nil {
		return false
	}
	for _, raw := range []string{b.Balance, b.OrderFrozenBalance, b.MinerLockedBalance, b.LiquidLockedBalance, b.WitnessLockedBalance, b.LeverageLockedBalance} {
		if (len(raw) > 1 && raw[0] == '0') || strings.Trim(raw, "0123456789") != "" {
			return false
		}
	}
	return true
}

func decodePageBalance(data []byte, record *pb.TokenBalanceRecord) error {
	err := proto.Unmarshal(data, record)
	if err == nil || len(data) == 0 || data[len(data)-1] != 0 {
		return err
	}
	                                                                         
	                                                                   
	for rest := data; len(rest) > 0; {
		if rest[0] == 0 && len(bytes.Trim(rest, "\x00")) == 0 {
			return proto.Unmarshal(data[:len(data)-len(rest)], record)
		}
		_, _, n := protowire.ConsumeField(rest)
		if n < 0 {
			return err
		}
		rest = rest[n:]
	}
	return err
}

                                                                             
                                                                                 
func (manager *Manager) AccountBalancePage(address, cursor string, limit int) (map[string]*pb.TokenBalance, string, error) {
	if (address != rent.RecycleFundAccount && !protocol.IsCanonicalAccountAddress(address)) ||
		(cursor != "" && !validBalancePageAsset(cursor)) || limit < 1 || limit > MaxAccountBalancePageSize {
		return nil, "", ErrAccountBalancePageQuery
	}
	prefix := keys.KeyBalancePrefix(address)
	startAfter := ""
	if cursor != "" {
		startAfter = keys.KeyBalance(address, cursor)
	}
	rows, err := manager.ScanKVWithLimitOrderedAfter(prefix, startAfter, limit+1, false)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		next = strings.TrimPrefix(rows[limit-1].Key, prefix)
	}
	balances := make(map[string]*pb.TokenBalance, len(rows))
	for _, row := range rows {
		asset, ok := strings.CutPrefix(row.Key, prefix)
		if !ok {
			return nil, "", fmt.Errorf("invalid balance key for %s", address)
		}
		var record pb.TokenBalanceRecord
		if err := decodePageBalance(row.Value, &record); err != nil || !ValidAccountBalancePageEntry(asset, record.Balance) {
			return nil, "", fmt.Errorf("invalid balance record for %s/%s", address, asset)
		}
		                                                                      
		                                                                   
		if (record.Address != "" && record.Address != address) || (record.Token != "" && record.Token != asset) {
			return nil, "", fmt.Errorf("balance identity mismatch for %s/%s", address, asset)
		}
		balances[asset] = record.Balance
	}
	return balances, next, nil
}
