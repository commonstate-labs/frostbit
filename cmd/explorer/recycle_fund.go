package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"dex/db"
	"dex/pb"
	"dex/rent"
)

const recycleFundPageLimit = 128

                                                                              
func (s *server) recycleFundInfo(ctx context.Context, node string) (*accountInfo, error) {
	if node == "" && s.nodeDB == nil {
		return nil, errors.New("node is not configured")
	}
	if node != "" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.timeout)
		defer cancel()
	}
	complete := true
	info := &accountInfo{
		Address: rent.RecycleFundAccount, AccountKind: "protocol", Exists: true,
		BalancesComplete: &complete,
		Balances:         make(map[string]*tokenBalance), TotalFBAsset: "0", FBBalanceBuckets: "0", FBIndexedClaims: "0",
	}
	for cursor := ""; ; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, next, err := s.recycleFundBalancePage(ctx, node, cursor)
		if err != nil {
			var status *nodeHTTPStatusError
			if node != "" && cursor == "" && errors.As(err, &status) && status.StatusCode == http.StatusNotFound {
				complete = false
				if err := s.readLegacyRecycleFund(ctx, node, info); err != nil {
					return nil, err
				}
				return info, nil
			}
			return nil, fmt.Errorf("read recycle fund balances: %w", err)
		}
		if page == nil || len(page) > recycleFundPageLimit {
			return nil, errors.New("invalid recycle fund balance page")
		}
		var last string
		for token, bal := range page {
			if token <= cursor || !db.ValidAccountBalancePageEntry(token, bal) {
				return nil, errors.New("invalid asset in recycle fund balance page")
			}
			last = max(last, token)
			info.addRecycleFundBalance(token, bal)
		}
		if next == "" {
			return info, nil
		}
		if next != last {
			return nil, errors.New("invalid recycle fund balance cursor")
		}
		cursor = next
	}
}

func (info *accountInfo) addRecycleFundBalance(token string, bal *pb.TokenBalance) {
	row := accountTokenBalance(bal)
	if row.Balance == "" {
		row.Balance = "0"
	}
	info.Balances[token] = row
	if token == rent.FeeToken {
		info.FBBalanceBuckets = rent.TokenBalanceTotal(bal).String()
		info.TotalFBAsset = info.FBBalanceBuckets
	}
}

                                                                         
                                                               
func (s *server) readLegacyRecycleFund(ctx context.Context, node string, info *accountInfo) error {
	balances, err := s.fetchAccountBalancesLegacy(ctx, node, rent.RecycleFundAccount)
	if err != nil {
		return err
	}
	for token, bal := range balances {
		if !db.ValidAccountBalancePageEntry(token, bal) {
			return errors.New("invalid asset in legacy recycle fund balances")
		}
		info.addRecycleFundBalance(token, bal)
	}
	                                                                     
	                                                                       
	if balances[rent.FeeToken] != nil {
		return nil
	}
	summary, _, err := s.fetchAccountAsset(ctx, node, rent.RecycleFundAccount, rent.FeeToken)
	if err != nil {
		return fmt.Errorf("read recycle fund FB summary: %w", err)
	}
	if summary.Owner != rent.RecycleFundAccount || summary.Token != rent.FeeToken ||
		summary.Total == "" || strings.Trim(summary.Total, "0123456789") != "" || (len(summary.Total) > 1 && summary.Total[0] == '0') ||
		summary.IndexedClaims != "0" || summary.Total != summary.BalanceBuckets {
		return errors.New("invalid recycle fund FB summary")
	}
	info.FBBalanceBuckets = summary.BalanceBuckets
	info.TotalFBAsset = summary.Total
	return nil
}

func (s *server) recycleFundBalancePage(ctx context.Context, node, cursor string) (map[string]*pb.TokenBalance, string, error) {
	if node == "" {
		return s.nodeDB.AccountBalancePage(rent.RecycleFundAccount, cursor, recycleFundPageLimit)
	}
	var page struct {
		Balances   map[string]*pb.TokenBalance `json:"balances"`
		NextCursor string                      `json:"next_cursor"`
		Error      string                      `json:"error"`
	}
	query := url.Values{
		"address": {rent.RecycleFundAccount},
		"limit":   {strconv.Itoa(recycleFundPageLimit)},
		"cursor":  {cursor},
	}
	if err := s.readWalletWitnessNodeJSON(ctx, node, "/account/balances/page", query, &page); err != nil {
		return nil, "", err
	}
	if page.Error != "" {
		return nil, "", errors.New(page.Error)
	}
	return page.Balances, page.NextCursor, nil
}
