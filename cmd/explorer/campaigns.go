package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"dex/assetid"
	"dex/incentive"

	"github.com/shopspring/decimal"
)

const (
	campaignsDataEnv         = "DEX_CAMPAIGNS_DATA"
	campaignsSchemaVersion   = 1
	maxCampaignFileBytes     = 8 << 20                   
	maxCampaignTotalBytes    = 16 << 20                
	maxCampaignCount         = 32
	maxEpochsPerCampaign     = 52
	maxUsersPerEpoch         = 10_000
	defaultCampaignPageLimit = 20
	maxCampaignPageLimit     = 100
	maxCampaignCursorLen     = 64
	campaignsReloadInterval  = 5 * time.Second
)

var (
	campaignIDRe       = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	epochIDRe          = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	campaignFilenameRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}\.json$`)
	dexAddressHexRe    = regexp.MustCompile(`^0x[0-9a-f]{40}$`)
	uintDecimalRe      = regexp.MustCompile(`^(?:0|[1-9][0-9]*)$`)

	validCampaignTypes = map[string]bool{
		"protocol_rebate":     true,
		"maker_incentive":     true,
		"validator_program":   true,
		"airdrop_claim":       true,
		"trading_competition": true,
	}
	validCampaignStatuses = map[string]bool{
		"permanent": true,
		"active":    true,
		"upcoming":  true,
		"ended":     true,
	}
	validEpochStatuses = map[string]bool{
		"live":     true,
		"settled":  true,
		"upcoming": true,
	}
	validSettlementModes = map[string]bool{
		"":                                true,
		string(incentive.ModeLinearSplit): true,
		string(incentive.ModeProductBoost): true,
	}
)

                                                                       

type campaignsFilePayload struct {
	Version   int               `json:"version"`
	UpdatedAt string            `json:"updated_at,omitempty"`
	Campaigns []campaignFileRow `json:"campaigns"`
}

type campaignFileRow struct {
	ID             string             `json:"id"`
	Type           string             `json:"type"`
	Status         string             `json:"status"`
	TitleZh        string             `json:"title_zh"`
	TitleEn        string             `json:"title_en"`
	SummaryZh      string             `json:"summary_zh"`
	SummaryEn      string             `json:"summary_en"`
	RulesZh        []string           `json:"rules_zh,omitempty"`
	RulesEn        []string           `json:"rules_en,omitempty"`
	CTARoute       string             `json:"cta_route,omitempty"`
	RewardToken    string             `json:"reward_token,omitempty"`
	RewardDecimals uint32             `json:"reward_decimals,omitempty"`
	Highlights     []campaignHighlight `json:"highlights,omitempty"`
	Epochs         []epochFilePayload `json:"epochs,omitempty"`
}

type campaignHighlight struct {
	LabelZh string `json:"label_zh"`
	LabelEn string `json:"label_en"`
	ValueZh string `json:"value_zh"`
	ValueEn string `json:"value_en"`
}

type epochFilePayload struct {
	CampaignID        string                 `json:"campaign_id,omitempty"`                                        
	EpochID           string                 `json:"epoch_id"`
	Status            string                 `json:"status"`
	StartTime         string                 `json:"start_time,omitempty"`
	EndTime           string                 `json:"end_time,omitempty"`
	UpdatedAt         string                 `json:"updated_at,omitempty"`
	Mode              string                 `json:"mode,omitempty"`
	TotalPoolRaw      string                 `json:"total_pool_raw"`
	DistributedRaw    string                 `json:"distributed_raw,omitempty"`
	UnallocatedRaw    string                 `json:"unallocated_raw,omitempty"`
	DustRemainderRaw  string                 `json:"dust_remainder_raw,omitempty"`
	TotalGasRebateRaw string                 `json:"total_gas_rebate_raw,omitempty"`
	BookPoolRatio     string                 `json:"book_pool_ratio,omitempty"`
	VolumePoolRatio   string                 `json:"volume_pool_ratio,omitempty"`
	SnapshotCount     int                    `json:"snapshot_count,omitempty"`
	Markets           []campaignMarketConfig `json:"markets,omitempty"`
	Users             []epochUserInput       `json:"users,omitempty"`
}

type campaignMarketConfig struct {
	Pair             string `json:"pair"`
	BaseToken        string `json:"base_token,omitempty"`
	QuoteToken       string `json:"quote_token,omitempty"`
	MarketType       string `json:"market_type"`
	MaxSpread        string `json:"max_spread,omitempty"`
	DecayExponent    int32  `json:"decay_exponent,omitempty"`
	MinOrderNotional string `json:"min_order_notional,omitempty"`
	CapLeverage      string `json:"cap_leverage,omitempty"`
}

type epochUserInput struct {
	Owner           string            `json:"owner"`
	BookScore       string            `json:"book_score,omitempty"`
	MakerVolume     string            `json:"maker_volume,omitempty"`
	ScoreShareBPS   *int              `json:"score_share_bps,omitempty"`
	BookPayoutRaw   string            `json:"book_payout_raw,omitempty"`
	VolumePayoutRaw string            `json:"volume_payout_raw,omitempty"`
	TotalPayoutRaw  string            `json:"total_payout_raw,omitempty"`
	GasRebateRaw    string            `json:"gas_rebate_raw,omitempty"`
	FeeRebates      map[string]string `json:"fee_rebates,omitempty"`
}

                                                                            

type campaignEpochSummary struct {
	EpochID           string                 `json:"epoch_id"`
	Status            string                 `json:"status"`
	StartTime         string                 `json:"start_time,omitempty"`
	EndTime           string                 `json:"end_time,omitempty"`
	UpdatedAt         string                 `json:"updated_at,omitempty"`
	Mode              string                 `json:"mode,omitempty"`
	TotalPoolRaw      string                 `json:"total_pool_raw"`
	DistributedRaw    string                 `json:"distributed_raw"`
	UnallocatedRaw    string                 `json:"unallocated_raw"`
	DustRemainderRaw  string                 `json:"dust_remainder_raw"`
	TotalGasRebateRaw string                 `json:"total_gas_rebate_raw"`
	BookPoolRatio     string                 `json:"book_pool_ratio,omitempty"`
	VolumePoolRatio   string                 `json:"volume_pool_ratio,omitempty"`
	SnapshotCount     int                    `json:"snapshot_count"`
	ParticipantCount  int                    `json:"participant_count"`
	Markets           []campaignMarketConfig `json:"markets,omitempty"`
}

type campaignSummary struct {
	ID             string                `json:"id"`
	Type           string                `json:"type"`
	Status         string                `json:"status"`
	TitleZh        string                `json:"title_zh"`
	TitleEn        string                `json:"title_en"`
	SummaryZh      string                `json:"summary_zh"`
	SummaryEn      string                `json:"summary_en"`
	RulesZh        []string              `json:"rules_zh,omitempty"`
	RulesEn        []string              `json:"rules_en,omitempty"`
	CTARoute       string                `json:"cta_route,omitempty"`
	RewardToken    string                `json:"reward_token"`
	RewardDecimals uint32                `json:"reward_decimals"`
	Highlights     []campaignHighlight   `json:"highlights,omitempty"`
	CurrentEpoch   *campaignEpochSummary `json:"current_epoch,omitempty"`
	EpochCount     int                   `json:"epoch_count"`
}

type campaignLeaderboardRow struct {
	Rank            int               `json:"rank"`
	Owner           string            `json:"owner"`
	BookScore       string            `json:"book_score"`
	MakerVolume     string            `json:"maker_volume"`
	ScoreShareBPS   int               `json:"score_share_bps"`
	BookPayoutRaw   string            `json:"book_payout_raw"`
	VolumePayoutRaw string            `json:"volume_payout_raw"`
	TotalPayoutRaw  string            `json:"total_payout_raw"`
	GasRebateRaw    string            `json:"gas_rebate_raw"`
	FeeRebates      map[string]string `json:"fee_rebates,omitempty"`
}

type indexedEpoch struct {
	summary     campaignEpochSummary
	rankedUsers []campaignLeaderboardRow
	byOwner     map[string]int                                            
}

type indexedCampaign struct {
	summary      campaignSummary
	epochs       []*indexedEpoch                        
	epochsByID   map[string]*indexedEpoch
	defaultEpoch *indexedEpoch
}

type campaignsSnapshot struct {
	DataSource string
	UpdatedAt  string
	Campaigns  []*indexedCampaign
	ByID       map[string]*indexedCampaign
}

type campaignsListResponse struct {
	DataSource string            `json:"data_source"`
	UpdatedAt  string            `json:"updated_at"`
	Campaigns  []campaignSummary `json:"campaigns"`
}

type campaignAddressLookup struct {
	Address string                  `json:"address"`
	Found   bool                    `json:"found"`
	Row     *campaignLeaderboardRow `json:"row,omitempty"`
}

type campaignEpochRef struct {
	EpochID          string `json:"epoch_id"`
	Status           string `json:"status"`
	StartTime        string `json:"start_time,omitempty"`
	EndTime          string `json:"end_time,omitempty"`
	TotalPoolRaw     string `json:"total_pool_raw"`
	ParticipantCount int    `json:"participant_count"`
}

type campaignLeaderboardResponse struct {
	DataSource string                   `json:"data_source"`
	UpdatedAt  string                   `json:"updated_at"`
	CampaignID string                   `json:"campaign_id"`
	Epoch      *campaignEpochSummary    `json:"epoch,omitempty"`
	Epochs     []campaignEpochRef       `json:"epochs"`
	Items      []campaignLeaderboardRow `json:"items"`
	Total      int                      `json:"total"`
	HasMore    bool                     `json:"has_more"`
	NextCursor string                   `json:"next_cursor,omitempty"`
	Lookup     *campaignAddressLookup   `json:"lookup,omitempty"`
}

type campaignAddressEntry struct {
	CampaignID     string                 `json:"campaign_id"`
	CampaignType   string                 `json:"campaign_type"`
	TitleZh        string                 `json:"title_zh"`
	TitleEn        string                 `json:"title_en"`
	RewardToken    string                 `json:"reward_token"`
	RewardDecimals uint32                 `json:"reward_decimals"`
	EpochID        string                 `json:"epoch_id"`
	EpochStatus    string                 `json:"epoch_status"`
	StartTime      string                 `json:"start_time,omitempty"`
	EndTime        string                 `json:"end_time,omitempty"`
	Row            campaignLeaderboardRow `json:"row"`
}

type campaignSettledTotal struct {
	RewardToken    string `json:"reward_token"`
	RewardDecimals uint32 `json:"reward_decimals"`
	TotalPayoutRaw string `json:"total_payout_raw"`
	GasRebateRaw   string `json:"gas_rebate_raw"`
	EpochsCount    int    `json:"epochs_count"`
}

type campaignAddressResponse struct {
	DataSource    string                 `json:"data_source"`
	UpdatedAt     string                 `json:"updated_at"`
	Address       string                 `json:"address"`
	Entries       []campaignAddressEntry `json:"entries"`
	SettledTotals []campaignSettledTotal `json:"settled_totals"`
}

                                                                   

type campaignStore struct {
	path              string
	snap              atomic.Pointer[campaignsSnapshot]
	lastCheckUnixNano atomic.Int64
	reloadMu          sync.Mutex
	lastFingerprint   string
	nowFn             func() time.Time
	reloadCount       atomic.Uint64
}

func newCampaignStore(path string) *campaignStore {
	s := &campaignStore{
		path:  strings.TrimSpace(path),
		nowFn: time.Now,
	}
	if s.path == "" {
		s.snap.Store(builtinDefaultCampaignsSnapshot())
		return s
	}
	snap, fp, err := loadCampaignsFromPath(s.path)
	if err != nil {
		log.Printf("[Campaigns] initial load from %q failed (falling back to builtin default): %v", s.path, err)
		s.snap.Store(builtinDefaultCampaignsSnapshot())
	} else {
		s.snap.Store(snap)
		s.lastFingerprint = fp
		s.reloadCount.Add(1)
	}
	s.lastCheckUnixNano.Store(s.nowFn().UnixNano())
	return s
}

func (s *campaignStore) snapshot() *campaignsSnapshot {
	if s == nil {
		return builtinDefaultCampaignsSnapshot()
	}
	if s.path == "" {
		return s.snap.Load()
	}
	now := s.nowFn()
	if now.UnixNano()-s.lastCheckUnixNano.Load() < int64(campaignsReloadInterval) {
		return s.snap.Load()
	}
	if !s.reloadMu.TryLock() {
		return s.snap.Load()
	}
	defer s.reloadMu.Unlock()
	now = s.nowFn()
	if now.UnixNano()-s.lastCheckUnixNano.Load() < int64(campaignsReloadInterval) {
		return s.snap.Load()
	}
	s.lastCheckUnixNano.Store(now.UnixNano())

	fp, err := fingerprintCampaignsPath(s.path)
	if err != nil {
		s.markDegraded(err)
		return s.snap.Load()
	}
	if fp == s.lastFingerprint && s.lastFingerprint != "" {
		return s.snap.Load()
	}
	next, loadedFP, err := loadCampaignsFromPath(s.path)
	if err != nil {
		s.markDegraded(err)
		return s.snap.Load()
	}
	s.lastFingerprint = loadedFP
	s.snap.Store(next)
	s.reloadCount.Add(1)
	return next
}

func (s *campaignStore) markDegraded(err error) {
	log.Printf("[Campaigns] reload from %q failed (keeping previous snapshot): %v", s.path, err)
	cur := s.snap.Load()
	if cur == nil || cur.DataSource == "degraded_stale" {
		return
	}
	cp := *cur
	cp.DataSource = "degraded_stale"
	s.snap.Store(&cp)
}

func builtinDefaultCampaignsSnapshot() *campaignsSnapshot {
	payload := campaignsFilePayload{
		Version:   campaignsSchemaVersion,
		UpdatedAt: "protocol-native",
		Campaigns: []campaignFileRow{
			{
				ID:             "protocol-maker-rebates",
				Type:           "protocol_rebate",
				Status:         "permanent",
				TitleZh:        "挂单交易赚返佣（永久生效）",
				TitleEn:        "Earn Rebates on Limit Orders (Permanent)",
				SummaryZh:      "不管是现货还是永续合约，只要你先挂单等别人来成交，不仅免手续费，平台还会每笔倒贴现金奖励，成交瞬间直接到账。",
				SummaryEn:      "On both spot and perpetual markets, posting a resting limit order that gets filled pays 0% fee and earns an instant cash rebate on every fill.",
				RulesZh: []string{
					"现货交易：挂单成交不仅 0 手续费，平台还额外奖励你 0.04%（比如成交 1 万 U 倒赚 4 U）；主动吃单收 0.05%（其中 0.04% 奖给挂单方、0.01% 给打包出块的节点）。",
					"永续合约：挂单成交 0 手续费，额外奖励 0.03%（成交 1 万 U 倒赚 3 U）；主动吃单收 0.05%，填了邀请人立享 9 折（只需 0.045%），邀请人同步赚 20% 返现。",
					"奖励完全来自同一笔交易的吃单手续费，不增发不通胀；自买自卖仍会净扣费用，防止恶意刷量。",
				},
				RulesEn: []string{
					"Spot trading: resting orders pay 0% fee and earn an extra +0.04% rebate ($4 per $10k filled); market-taking orders pay 0.05% (0.04% to the resting order, 0.01% to the block producer).",
					"Perpetuals: resting orders pay 0% fee and earn +0.03% ($3 per $10k filled); market-taking orders pay 0.05%, or 0.045% (10% off) with a referrer who earns 20% cashback.",
					"All rebates come directly from the matching taker fee with zero token inflation; self-trading still incurs a net fee.",
				},
				CTARoute:       "#trading",
				RewardToken:    assetid.FB,
				RewardDecimals: 8,
				Highlights: []campaignHighlight{
					{LabelZh: "现货挂单奖励", LabelEn: "Spot Resting Rebate", ValueZh: "免手续费 + 倒赚 0.04%", ValueEn: "0% Fee + Earn 0.04%"},
					{LabelZh: "合约挂单奖励", LabelEn: "Perp Resting Rebate", ValueZh: "免手续费 + 倒赚 0.03%", ValueEn: "0% Fee + Earn 0.03%"},
					{LabelZh: "主动吃单费率", LabelEn: "Instant Fill Fee", ValueZh: "0.05%（邀请 9 折）", ValueEn: "0.05% (10% off w/ ref)"},
					{LabelZh: "邀请好友返现", LabelEn: "Referral Cashback", ValueZh: "永久 20% 返现", ValueEn: "20% Cashback"},
				},
			},
			{
				ID:             "cold-start-maker-incentive",
				Type:           "maker_incentive",
				Status:         "upcoming",
				TitleZh:        "挂单深度周榜（每周瓜分 FB 奖池）",
				TitleEn:        "Weekly Orderbook Depth Pool (FB Rewards)",
				SummaryZh:      "在热门现货和合约交易对上同时挂买单和卖单、帮大家把买卖价差压窄，每周就能按贡献瓜分固定 FB 奖池。",
				SummaryEn:      "Keep buy and sell limit orders close to market price on core pairs to share a fixed weekly FB reward pool.",
				RulesZh: []string{
					"挂单质量占 80%：系统每分钟随机拍一次盘口，挂单越贴近市场价、买卖两边挂得越均衡，拿分越高；只挂一边或离市价太远的挂单不计分。",
					"真实成交占 20%：只统计和真实对手方成交的挂单量，自买自卖和异常对敲会自动剔除，防止刷分。",
					"每周公开账单：每期结束后透明公示总奖池、发放总额和每个地址的明细，人人可核对。",
				},
				RulesEn: []string{
					"Orderbook quality (80%): random snapshots reward balanced buy & sell orders placed close to the market price; one-sided or far-away orders earn zero.",
					"Genuine fills (20%): counts real maker fills while automatically filtering out self-trades and wash trading.",
					"Transparent weekly payouts: every settled round publishes the full reward pool breakdown and per-address amounts.",
				},
				CTARoute:       "#trading",
				RewardToken:    assetid.FB,
				RewardDecimals: 8,
				Highlights: []campaignHighlight{
					{LabelZh: "瓜分方式", LabelEn: "How You Score", ValueZh: "80% 贴价双边挂单 + 20% 真实成交", ValueEn: "80% Tight Quotes + 20% Real Fills"},
					{LabelZh: "公平防刷", LabelEn: "Fairness Guard", ValueZh: "随机抽查 + 剔除自买自卖", ValueEn: "Random Snapshots + Anti-Wash"},
				},
			},
			{
				ID:             "genesis-validator-program",
				Type:           "validator_program",
				Status:         "upcoming",
				TitleZh:        "社区节点挖矿计划",
				TitleEn:        "Community Node Mining Program",
				SummaryZh:      "运行一台节点一起维护网络出块与跨链安全，质押 32 FB 即可参与挖矿，还能自动分走现货交易手续费。",
				SummaryEn:      "Run a node to help produce blocks and secure cross-chain custody. Stake 32 FB to earn block rewards plus a share of spot trading fees.",
				RulesZh: []string{
					"质押 32 FB 并保持节点稳定在线，就能参与出块领取基础挖矿奖励。",
					"每次成功出块，还能自动获得这个区块内现货成交 0.01% 的手续费分成。",
				},
				RulesEn: []string{
					"Stake 32 FB and keep your node online to participate in block production and earn mining rewards.",
					"Every block you produce also automatically credits you 0.01% of matched spot trading volume in that block.",
				},
				CTARoute:       "#miner_status",
				RewardToken:    assetid.FB,
				RewardDecimals: 8,
			},
		},
	}
	snap, err := buildCampaignsSnapshot(payload, "builtin_default")
	if err != nil {
		panic("invalid builtin campaigns snapshot: " + err.Error())
	}
	return snap
}

                                                                 

func rejectSymlinkStat(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("campaigns path must not be a symlink: %s", path)
	}
	return info, nil
}

func resolveCampaignFiles(root string) (manifest string, epochFiles []string, err error) {
	clean := filepath.Clean(root)
	info, err := rejectSymlinkStat(clean)
	if err != nil {
		return "", nil, err
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return "", nil, fmt.Errorf("campaigns path is not a regular file or directory")
		}
		return clean, nil, nil
	}
	manifest = filepath.Join(clean, "campaigns.json")
	mInfo, err := rejectSymlinkStat(manifest)
	if err != nil {
		return "", nil, err
	}
	if !mInfo.Mode().IsRegular() {
		return "", nil, fmt.Errorf("campaigns.json must be a regular file")
	}
	epochsDir := filepath.Join(clean, "epochs")
	eInfo, err := os.Lstat(epochsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return manifest, nil, nil
		}
		return "", nil, err
	}
	if eInfo.Mode()&os.ModeSymlink != 0 || !eInfo.IsDir() {
		return "", nil, fmt.Errorf("epochs path must be a regular directory")
	}
	entries, err := os.ReadDir(epochsDir)
	if err != nil {
		return "", nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		name := entry.Name()
		if !campaignFilenameRe.MatchString(name) {
			return "", nil, fmt.Errorf("invalid epoch filename %q", name)
		}
		full := filepath.Join(epochsDir, name)
		fi, err := rejectSymlinkStat(full)
		if err != nil {
			return "", nil, err
		}
		if !fi.Mode().IsRegular() {
			return "", nil, fmt.Errorf("epoch entry %q must be a regular file", name)
		}
		epochFiles = append(epochFiles, full)
	}
	return manifest, epochFiles, nil
}

func fingerprintCampaignsPath(root string) (string, error) {
	manifest, epochFiles, err := resolveCampaignFiles(root)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	files := append([]string{manifest}, epochFiles...)
	for _, p := range files {
		fi, err := rejectSymlinkStat(p)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s|%d|%d\n", p, fi.Size(), fi.ModTime().UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func readBoundedRegularFile(path string, totalRead *int64) ([]byte, error) {
	fi, err := rejectSymlinkStat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file: %s", path)
	}
	if fi.Size() > maxCampaignFileBytes {
		return nil, fmt.Errorf("campaign file %s exceeds %d bytes", filepath.Base(path), maxCampaignFileBytes)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxCampaignFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxCampaignFileBytes {
		return nil, fmt.Errorf("campaign file %s exceeds %d bytes", filepath.Base(path), maxCampaignFileBytes)
	}
	*totalRead += int64(len(data))
	if *totalRead > maxCampaignTotalBytes {
		return nil, fmt.Errorf("campaigns total data exceeds %d bytes", maxCampaignTotalBytes)
	}
	return data, nil
}

func decodeStrictJSON(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("JSON file must contain a single object")
	}
	return nil
}

func loadCampaignsFromPath(root string) (*campaignsSnapshot, string, error) {
	manifest, epochFiles, err := resolveCampaignFiles(root)
	if err != nil {
		return nil, "", err
	}
	var totalBytes int64
	rawManifest, err := readBoundedRegularFile(manifest, &totalBytes)
	if err != nil {
		return nil, "", err
	}
	var payload campaignsFilePayload
	if err := decodeStrictJSON(rawManifest, &payload); err != nil {
		return nil, "", fmt.Errorf("decode %s: %w", filepath.Base(manifest), err)
	}
	                                                                      
	if len(epochFiles) > 0 {
		byID := make(map[string]int, len(payload.Campaigns))
		for i := range payload.Campaigns {
			byID[payload.Campaigns[i].ID] = i
		}
		for _, epPath := range epochFiles {
			rawEpoch, err := readBoundedRegularFile(epPath, &totalBytes)
			if err != nil {
				return nil, "", err
			}
			var ep epochFilePayload
			if err := decodeStrictJSON(rawEpoch, &ep); err != nil {
				return nil, "", fmt.Errorf("decode %s: %w", filepath.Base(epPath), err)
			}
			idx, ok := byID[ep.CampaignID]
			if !ok {
				return nil, "", fmt.Errorf("epoch file %s references unknown campaign_id %q", filepath.Base(epPath), ep.CampaignID)
			}
			payload.Campaigns[idx].Epochs = append(payload.Campaigns[idx].Epochs, ep)
		}
	}
	snap, err := buildCampaignsSnapshot(payload, "file")
	if err != nil {
		return nil, "", err
	}
	fp, err := fingerprintCampaignsPath(root)
	if err != nil {
		return nil, "", err
	}
	return snap, fp, nil
}

func parseNonNegativeBigInt(raw, field string, defaultZero bool) (*big.Int, string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		if defaultZero {
			return new(big.Int), "0", nil
		}
		return nil, "", fmt.Errorf("%s is required", field)
	}
	if !uintDecimalRe.MatchString(s) {
		return nil, "", fmt.Errorf("invalid non-negative integer %s=%q", field, raw)
	}
	v, ok := new(big.Int).SetString(s, 10)
	if !ok || v.Sign() < 0 {
		return nil, "", fmt.Errorf("invalid non-negative integer %s=%q", field, raw)
	}
	return v, v.String(), nil
}

func parseNonNegativeDecimal(raw, field string) (decimal.Decimal, string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return decimal.Zero, "0", nil
	}
	d, err := decimal.NewFromString(s)
	if err != nil || d.Sign() < 0 {
		return decimal.Zero, "", fmt.Errorf("invalid non-negative decimal %s=%q", field, raw)
	}
	return d, d.String(), nil
}

func buildCampaignsSnapshot(payload campaignsFilePayload, source string) (*campaignsSnapshot, error) {
	if payload.Version != campaignsSchemaVersion {
		return nil, fmt.Errorf("unsupported campaigns schema version %d", payload.Version)
	}
	if len(payload.Campaigns) == 0 {
		return nil, fmt.Errorf("campaigns list must not be empty")
	}
	if len(payload.Campaigns) > maxCampaignCount {
		return nil, fmt.Errorf("campaigns count %d exceeds limit %d", len(payload.Campaigns), maxCampaignCount)
	}
	snap := &campaignsSnapshot{
		DataSource: source,
		UpdatedAt:  strings.TrimSpace(payload.UpdatedAt),
		Campaigns:  make([]*indexedCampaign, 0, len(payload.Campaigns)),
		ByID:       make(map[string]*indexedCampaign, len(payload.Campaigns)),
	}
	for _, c := range payload.Campaigns {
		if !campaignIDRe.MatchString(c.ID) {
			return nil, fmt.Errorf("invalid campaign id %q", c.ID)
		}
		if _, dup := snap.ByID[c.ID]; dup {
			return nil, fmt.Errorf("duplicate campaign id %q", c.ID)
		}
		if !validCampaignTypes[c.Type] {
			return nil, fmt.Errorf("unsupported campaign type %q", c.Type)
		}
		if !validCampaignStatuses[c.Status] {
			return nil, fmt.Errorf("unsupported campaign status %q", c.Status)
		}
		if strings.TrimSpace(c.TitleZh) == "" && strings.TrimSpace(c.TitleEn) == "" {
			return nil, fmt.Errorf("campaign %q requires title", c.ID)
		}
		if len(c.Epochs) > maxEpochsPerCampaign {
			return nil, fmt.Errorf("campaign %q epochs %d exceeds limit %d", c.ID, len(c.Epochs), maxEpochsPerCampaign)
		}
		rewardToken := strings.TrimSpace(c.RewardToken)
		if rewardToken == "" {
			rewardToken = assetid.FB
		}
		rewardDecimals := c.RewardDecimals
		if rewardDecimals == 0 {
			rewardDecimals = 8
		}
		ic := &indexedCampaign{
			summary: campaignSummary{
				ID:             c.ID,
				Type:           c.Type,
				Status:         c.Status,
				TitleZh:        strings.TrimSpace(c.TitleZh),
				TitleEn:        strings.TrimSpace(c.TitleEn),
				SummaryZh:      strings.TrimSpace(c.SummaryZh),
				SummaryEn:      strings.TrimSpace(c.SummaryEn),
				RulesZh:        c.RulesZh,
				RulesEn:        c.RulesEn,
				CTARoute:       strings.TrimSpace(c.CTARoute),
				RewardToken:    rewardToken,
				RewardDecimals: rewardDecimals,
				Highlights:     c.Highlights,
				EpochCount:     len(c.Epochs),
			},
			epochs:     make([]*indexedEpoch, 0, len(c.Epochs)),
			epochsByID: make(map[string]*indexedEpoch, len(c.Epochs)),
		}
		for _, ep := range c.Epochs {
			ie, err := buildIndexedEpoch(c.ID, ep)
			if err != nil {
				return nil, err
			}
			if _, dup := ic.epochsByID[ie.summary.EpochID]; dup {
				return nil, fmt.Errorf("campaign %q duplicate epoch_id %q", c.ID, ie.summary.EpochID)
			}
			ic.epochs = append(ic.epochs, ie)
			ic.epochsByID[ie.summary.EpochID] = ie
		}
		                                                                                             
		sort.SliceStable(ic.epochs, func(i, j int) bool {
			ri, rj := epochStatusOrder(ic.epochs[i].summary.Status), epochStatusOrder(ic.epochs[j].summary.Status)
			if ri != rj {
				return ri < rj
			}
			if ic.epochs[i].summary.StartTime != ic.epochs[j].summary.StartTime {
				return ic.epochs[i].summary.StartTime > ic.epochs[j].summary.StartTime
			}
			return ic.epochs[i].summary.EpochID > ic.epochs[j].summary.EpochID
		})
		if len(ic.epochs) > 0 {
			ic.defaultEpoch = ic.epochs[0]
			sumCopy := ic.defaultEpoch.summary
			ic.summary.CurrentEpoch = &sumCopy
		}
		snap.Campaigns = append(snap.Campaigns, ic)
		snap.ByID[c.ID] = ic
	}
	return snap, nil
}

func epochStatusOrder(status string) int {
	switch status {
	case "live":
		return 0
	case "settled":
		return 1
	default:
		return 2
	}
}

type sortableUserRow struct {
	row         campaignLeaderboardRow
	totalPayout *big.Int
	bookScore   decimal.Decimal
	makerVolume decimal.Decimal
	explicitBPS bool
}

func buildIndexedEpoch(campaignID string, ep epochFilePayload) (*indexedEpoch, error) {
	if !epochIDRe.MatchString(ep.EpochID) {
		return nil, fmt.Errorf("campaign %q invalid epoch_id %q", campaignID, ep.EpochID)
	}
	if !validEpochStatuses[ep.Status] {
		return nil, fmt.Errorf("campaign %q epoch %q invalid status %q", campaignID, ep.EpochID, ep.Status)
	}
	if !validSettlementModes[ep.Mode] {
		return nil, fmt.Errorf("campaign %q epoch %q invalid mode %q", campaignID, ep.EpochID, ep.Mode)
	}
	if ep.SnapshotCount < 0 {
		return nil, fmt.Errorf("campaign %q epoch %q negative snapshot_count", campaignID, ep.EpochID)
	}
	if len(ep.Users) > maxUsersPerEpoch {
		return nil, fmt.Errorf("campaign %q epoch %q users %d exceeds limit %d", campaignID, ep.EpochID, len(ep.Users), maxUsersPerEpoch)
	}
	totalPool, totalPoolStr, err := parseNonNegativeBigInt(ep.TotalPoolRaw, "total_pool_raw", false)
	if err != nil {
		return nil, err
	}
	distributed, distributedStr, err := parseNonNegativeBigInt(ep.DistributedRaw, "distributed_raw", true)
	if err != nil {
		return nil, err
	}
	unallocated, unallocatedStr, err := parseNonNegativeBigInt(ep.UnallocatedRaw, "unallocated_raw", true)
	if err != nil {
		return nil, err
	}
	dust, dustStr, err := parseNonNegativeBigInt(ep.DustRemainderRaw, "dust_remainder_raw", true)
	if err != nil {
		return nil, err
	}
	_, totalGasStr, err := parseNonNegativeBigInt(ep.TotalGasRebateRaw, "total_gas_rebate_raw", true)
	if err != nil {
		return nil, err
	}
	if ep.Status == "settled" {
		sum := new(big.Int).Add(distributed, unallocated)
		sum.Add(sum, dust)
		if sum.Cmp(totalPool) != 0 {
			return nil, fmt.Errorf("campaign %q epoch %q conservation mismatch: distributed(%s)+unallocated(%s)+dust(%s) != total_pool(%s)",
				campaignID, ep.EpochID, distributedStr, unallocatedStr, dustStr, totalPoolStr)
		}
	}
	for _, m := range ep.Markets {
		if strings.TrimSpace(m.Pair) == "" || (m.MarketType != string(incentive.MarketSpot) && m.MarketType != string(incentive.MarketPerp)) {
			return nil, fmt.Errorf("campaign %q epoch %q invalid market config %+v", campaignID, ep.EpochID, m)
		}
	}

	seen := make(map[string]struct{}, len(ep.Users))
	rows := make([]sortableUserRow, 0, len(ep.Users))
	totalBookScore := decimal.Zero
	sumUserPayout := new(big.Int)

	for _, u := range ep.Users {
		owner := incentive.NormalizeAddress(u.Owner)
		if !dexAddressHexRe.MatchString(owner) {
			return nil, fmt.Errorf("campaign %q epoch %q invalid owner address %q", campaignID, ep.EpochID, u.Owner)
		}
		if _, dup := seen[owner]; dup {
			return nil, fmt.Errorf("campaign %q epoch %q duplicate owner %q", campaignID, ep.EpochID, owner)
		}
		seen[owner] = struct{}{}

		bookScore, bookScoreStr, err := parseNonNegativeDecimal(u.BookScore, "book_score")
		if err != nil {
			return nil, err
		}
		makerVol, makerVolStr, err := parseNonNegativeDecimal(u.MakerVolume, "maker_volume")
		if err != nil {
			return nil, err
		}
		_, bookPayoutStr, err := parseNonNegativeBigInt(u.BookPayoutRaw, "book_payout_raw", true)
		if err != nil {
			return nil, err
		}
		_, volPayoutStr, err := parseNonNegativeBigInt(u.VolumePayoutRaw, "volume_payout_raw", true)
		if err != nil {
			return nil, err
		}
		totalPayout, totalPayoutStr, err := parseNonNegativeBigInt(u.TotalPayoutRaw, "total_payout_raw", true)
		if err != nil {
			return nil, err
		}
		_, gasRebateStr, err := parseNonNegativeBigInt(u.GasRebateRaw, "gas_rebate_raw", true)
		if err != nil {
			return nil, err
		}
		var shareBPS int
		var explicitBPS bool
		if u.ScoreShareBPS != nil {
			if *u.ScoreShareBPS < 0 || *u.ScoreShareBPS > 10_000 {
				return nil, fmt.Errorf("campaign %q epoch %q invalid score_share_bps=%d", campaignID, ep.EpochID, *u.ScoreShareBPS)
			}
			shareBPS = *u.ScoreShareBPS
			explicitBPS = true
		}
		totalBookScore = totalBookScore.Add(bookScore)
		sumUserPayout.Add(sumUserPayout, totalPayout)
		rows = append(rows, sortableUserRow{
			row: campaignLeaderboardRow{
				Owner:           owner,
				BookScore:       bookScoreStr,
				MakerVolume:     makerVolStr,
				ScoreShareBPS:   shareBPS,
				BookPayoutRaw:   bookPayoutStr,
				VolumePayoutRaw: volPayoutStr,
				TotalPayoutRaw:  totalPayoutStr,
				GasRebateRaw:    gasRebateStr,
				FeeRebates:      u.FeeRebates,
			},
			totalPayout: totalPayout,
			bookScore:   bookScore,
			makerVolume: makerVol,
			explicitBPS: explicitBPS,
		})
	}
	if ep.Status == "settled" && sumUserPayout.Cmp(distributed) != 0 {
		return nil, fmt.Errorf("campaign %q epoch %q user payout sum(%s) != distributed_raw(%s)",
			campaignID, ep.EpochID, sumUserPayout.String(), distributedStr)
	}

	sort.Slice(rows, func(i, j int) bool {
		if c := rows[i].totalPayout.Cmp(rows[j].totalPayout); c != 0 {
			return c > 0
		}
		if c := rows[i].bookScore.Cmp(rows[j].bookScore); c != 0 {
			return c > 0
		}
		if c := rows[i].makerVolume.Cmp(rows[j].makerVolume); c != 0 {
			return c > 0
		}
		return rows[i].row.Owner < rows[j].row.Owner
	})

	bpsScale := decimal.NewFromInt(10_000)
	ranked := make([]campaignLeaderboardRow, len(rows))
	byOwner := make(map[string]int, len(rows))
	for i := range rows {
		r := rows[i].row
		r.Rank = i + 1
		if !rows[i].explicitBPS && totalBookScore.Sign() > 0 && rows[i].bookScore.Sign() > 0 {
			r.ScoreShareBPS = int(rows[i].bookScore.Mul(bpsScale).DivRound(totalBookScore, 0).IntPart())
		}
		ranked[i] = r
		byOwner[r.Owner] = i
	}

	return &indexedEpoch{
		summary: campaignEpochSummary{
			EpochID:           ep.EpochID,
			Status:            ep.Status,
			StartTime:         strings.TrimSpace(ep.StartTime),
			EndTime:           strings.TrimSpace(ep.EndTime),
			UpdatedAt:         strings.TrimSpace(ep.UpdatedAt),
			Mode:              ep.Mode,
			TotalPoolRaw:      totalPoolStr,
			DistributedRaw:    distributedStr,
			UnallocatedRaw:    unallocatedStr,
			DustRemainderRaw:  dustStr,
			TotalGasRebateRaw: totalGasStr,
			BookPoolRatio:     strings.TrimSpace(ep.BookPoolRatio),
			VolumePoolRatio:   strings.TrimSpace(ep.VolumePoolRatio),
			SnapshotCount:     ep.SnapshotCount,
			ParticipantCount:  len(ranked),
			Markets:           ep.Markets,
		},
		rankedUsers: ranked,
		byOwner:     byOwner,
	}, nil
}

                                      

func writeCampaignError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(APIError{Code: code, Error: msg})
}

func requireCampaignGET(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeCampaignError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "GET required")
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	return true
}

func encodeCampaignCursor(offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte("r:" + strconv.Itoa(offset)))
}

func decodeCampaignCursor(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	if len(raw) > maxCampaignCursorLen {
		return 0, fmt.Errorf("cursor too long")
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid cursor encoding")
	}
	s := string(b)
	if !strings.HasPrefix(s, "r:") {
		return 0, fmt.Errorf("invalid cursor format")
	}
	n, err := strconv.Atoi(strings.TrimPrefix(s, "r:"))
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid cursor offset")
	}
	return n, nil
}

func (s *server) handleCampaignsList(w http.ResponseWriter, r *http.Request) {
	if !requireCampaignGET(w, r) {
		return
	}
	q := r.URL.Query()
	typeFilter := strings.TrimSpace(q.Get("type"))
	statusFilter := strings.TrimSpace(q.Get("status"))
	if typeFilter != "" && !validCampaignTypes[typeFilter] {
		writeCampaignError(w, http.StatusBadRequest, "INVALID_PARAMS", "invalid campaign type filter")
		return
	}
	if statusFilter != "" && !validCampaignStatuses[statusFilter] {
		writeCampaignError(w, http.StatusBadRequest, "INVALID_PARAMS", "invalid campaign status filter")
		return
	}
	snap := s.campaignsStore.snapshot()
	out := make([]campaignSummary, 0, len(snap.Campaigns))
	for _, c := range snap.Campaigns {
		if typeFilter != "" && c.summary.Type != typeFilter {
			continue
		}
		if statusFilter != "" && c.summary.Status != statusFilter {
			continue
		}
		out = append(out, c.summary)
	}
	_ = json.NewEncoder(w).Encode(campaignsListResponse{
		DataSource: snap.DataSource,
		UpdatedAt:  snap.UpdatedAt,
		Campaigns:  out,
	})
}

func (s *server) handleCampaignLeaderboard(w http.ResponseWriter, r *http.Request) {
	if !requireCampaignGET(w, r) {
		return
	}
	q := r.URL.Query()
	campaignID := strings.TrimSpace(q.Get("campaign_id"))
	if !campaignIDRe.MatchString(campaignID) {
		writeCampaignError(w, http.StatusBadRequest, "INVALID_PARAMS", "invalid or missing campaign_id")
		return
	}
	limit := defaultCampaignPageLimit
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		n, err := strconv.Atoi(rawLimit)
		if err != nil || n <= 0 {
			writeCampaignError(w, http.StatusBadRequest, "INVALID_PARAMS", "limit must be a positive integer")
			return
		}
		if n > maxCampaignPageLimit {
			n = maxCampaignPageLimit
		}
		limit = n
	}
	offset, err := decodeCampaignCursor(strings.TrimSpace(q.Get("cursor")))
	if err != nil {
		writeCampaignError(w, http.StatusBadRequest, "INVALID_PARAMS", err.Error())
		return
	}
	lookupAddr := incentive.NormalizeAddress(q.Get("address"))
	if lookupAddr != "" && !dexAddressHexRe.MatchString(lookupAddr) {
		writeCampaignError(w, http.StatusBadRequest, "INVALID_PARAMS", "invalid address")
		return
	}

	snap := s.campaignsStore.snapshot()
	camp, ok := snap.ByID[campaignID]
	if !ok {
		writeCampaignError(w, http.StatusNotFound, "NOT_FOUND", "campaign not found")
		return
	}
	epochRefs := make([]campaignEpochRef, len(camp.epochs))
	for i, ep := range camp.epochs {
		epochRefs[i] = campaignEpochRef{
			EpochID:          ep.summary.EpochID,
			Status:           ep.summary.Status,
			StartTime:        ep.summary.StartTime,
			EndTime:          ep.summary.EndTime,
			TotalPoolRaw:     ep.summary.TotalPoolRaw,
			ParticipantCount: ep.summary.ParticipantCount,
		}
	}

	epochID := strings.TrimSpace(q.Get("epoch_id"))
	var selected *indexedEpoch
	if epochID != "" {
		if !epochIDRe.MatchString(epochID) {
			writeCampaignError(w, http.StatusBadRequest, "INVALID_PARAMS", "invalid epoch_id")
			return
		}
		selected = camp.epochsByID[epochID]
		if selected == nil {
			writeCampaignError(w, http.StatusNotFound, "NOT_FOUND", "epoch not found")
			return
		}
	} else {
		selected = camp.defaultEpoch
	}

	resp := campaignLeaderboardResponse{
		DataSource: snap.DataSource,
		UpdatedAt:  snap.UpdatedAt,
		CampaignID: campaignID,
		Epochs:     epochRefs,
		Items:      []campaignLeaderboardRow{},
	}
	if selected != nil {
		sumCopy := selected.summary
		resp.Epoch = &sumCopy
		total := len(selected.rankedUsers)
		resp.Total = total
		if offset < total {
			end := offset + limit
			if end > total {
				end = total
			}
			resp.Items = selected.rankedUsers[offset:end]
			if end < total {
				resp.HasMore = true
				resp.NextCursor = encodeCampaignCursor(end)
			}
		}
		if lookupAddr != "" {
			lk := &campaignAddressLookup{Address: lookupAddr}
			if idx, found := selected.byOwner[lookupAddr]; found {
				rowCopy := selected.rankedUsers[idx]
				lk.Found = true
				lk.Row = &rowCopy
			}
			resp.Lookup = lk
		}
	} else if lookupAddr != "" {
		resp.Lookup = &campaignAddressLookup{Address: lookupAddr, Found: false}
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *server) handleCampaignAddress(w http.ResponseWriter, r *http.Request) {
	if !requireCampaignGET(w, r) {
		return
	}
	q := r.URL.Query()
	addr := incentive.NormalizeAddress(q.Get("address"))
	if !dexAddressHexRe.MatchString(addr) {
		writeCampaignError(w, http.StatusBadRequest, "INVALID_PARAMS", "invalid or missing address")
		return
	}
	campaignFilter := strings.TrimSpace(q.Get("campaign_id"))
	if campaignFilter != "" && !campaignIDRe.MatchString(campaignFilter) {
		writeCampaignError(w, http.StatusBadRequest, "INVALID_PARAMS", "invalid campaign_id")
		return
	}

	snap := s.campaignsStore.snapshot()
	if campaignFilter != "" {
		if _, ok := snap.ByID[campaignFilter]; !ok {
			writeCampaignError(w, http.StatusNotFound, "NOT_FOUND", "campaign not found")
			return
		}
	}

	type aggBucket struct {
		decimals uint32
		payout   *big.Int
		gas      *big.Int
		count    int
	}
	totals := make(map[string]*aggBucket)
	entries := make([]campaignAddressEntry, 0)

	for _, camp := range snap.Campaigns {
		if campaignFilter != "" && camp.summary.ID != campaignFilter {
			continue
		}
		for _, ep := range camp.epochs {
			idx, ok := ep.byOwner[addr]
			if !ok {
				continue
			}
			row := ep.rankedUsers[idx]
			entries = append(entries, campaignAddressEntry{
				CampaignID:     camp.summary.ID,
				CampaignType:   camp.summary.Type,
				TitleZh:        camp.summary.TitleZh,
				TitleEn:        camp.summary.TitleEn,
				RewardToken:    camp.summary.RewardToken,
				RewardDecimals: camp.summary.RewardDecimals,
				EpochID:        ep.summary.EpochID,
				EpochStatus:    ep.summary.Status,
				StartTime:      ep.summary.StartTime,
				EndTime:        ep.summary.EndTime,
				Row:            row,
			})
			if ep.summary.Status == "settled" {
				b := totals[camp.summary.RewardToken]
				if b == nil {
					b = &aggBucket{decimals: camp.summary.RewardDecimals, payout: new(big.Int), gas: new(big.Int)}
					totals[camp.summary.RewardToken] = b
				}
				if v, ok := new(big.Int).SetString(row.TotalPayoutRaw, 10); ok {
					b.payout.Add(b.payout, v)
				}
				if v, ok := new(big.Int).SetString(row.GasRebateRaw, 10); ok {
					b.gas.Add(b.gas, v)
				}
				b.count++
			}
		}
	}

	tokens := make([]string, 0, len(totals))
	for tok := range totals {
		tokens = append(tokens, tok)
	}
	sort.Strings(tokens)
	settledTotals := make([]campaignSettledTotal, 0, len(tokens))
	for _, tok := range tokens {
		b := totals[tok]
		settledTotals = append(settledTotals, campaignSettledTotal{
			RewardToken:    tok,
			RewardDecimals: b.decimals,
			TotalPayoutRaw: b.payout.String(),
			GasRebateRaw:   b.gas.String(),
			EpochsCount:    b.count,
		})
	}

	_ = json.NewEncoder(w).Encode(campaignAddressResponse{
		DataSource:    snap.DataSource,
		UpdatedAt:     snap.UpdatedAt,
		Address:       addr,
		Entries:       entries,
		SettledTotals: settledTotals,
	})
}
