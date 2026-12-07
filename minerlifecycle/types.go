                                                                              
                                                                                
package minerlifecycle

type Status struct {
	SchemaVersion         int       `json:"schema_version"`
	ChainID               string    `json:"chain_id"`
	Address               string    `json:"address"`
	NodeAddress           string    `json:"node_address"`
	ObservedHeight        string    `json:"observed_height"`
	ObservedBlockID       string    `json:"observed_block_id"`
	Consistent            bool      `json:"consistent"`
	Account               Account   `json:"account"`
	Liveness              *Liveness `json:"liveness,omitempty"`
	Network               *Network  `json:"network,omitempty"`
	Exit                  Exit      `json:"exit"`
	Custody               Custody   `json:"custody"`
	Pending               Pending   `json:"pending"`
	MiningAndCustodyClear bool      `json:"mining_and_custody_clear"`
	OtherRolesChecked     bool      `json:"other_roles_checked"`
	Receipt               *Receipt  `json:"receipt,omitempty"`
	Warnings              []string  `json:"warnings"`
	Error                 string    `json:"error,omitempty"`
}
type Network struct {
	ActiveCount    int `json:"active_count"`
	ProbationCount int `json:"probation_count"`
	                                                                          
	                                                                          
	ExitingCount    *int   `json:"exiting_count,omitempty"`
	ProcessedHeight string `json:"processed_height"`
}

type Account struct {
	MinerIdentityComplete bool   `json:"miner_identity_complete"`
	BLS12381Ready         bool   `json:"bls12381_ready"`
	Exists                bool   `json:"exists"`
	IsMiner               bool   `json:"is_miner"`
	Endpoint              string `json:"endpoint,omitempty"`
	RewardAddress         string `json:"reward_address,omitempty"`
	FinalizedNonce        string `json:"finalized_nonce"`
	MinerLocked           string `json:"miner_locked"`
}
type Liveness struct {
	State      string `json:"state"`
	JoinHeight string `json:"join_height"`
	ExitHeight string `json:"exit_height"`
	Kicked     bool   `json:"kicked"`
}
type Exit struct {
	                                                                         
	                                                                    
	Phase                 string   `json:"phase"`
	ExitHeight            string   `json:"exit_height,omitempty"`
	EarliestReleaseHeight string   `json:"earliest_release_height,omitempty"`
	RemainingFreezeBlocks string   `json:"remaining_freeze_blocks,omitempty"`
	Blockers              []Reason `json:"blockers"`
}
type Reason struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Chain   string `json:"chain,omitempty"`
	VaultID string `json:"vault_id,omitempty"`
	EpochID string `json:"epoch_id,omitempty"`
}
type Custody struct {
	Complete bool   `json:"complete"`
	Duties   []Duty `json:"duties"`
}
type Duty struct {
	Kind          string `json:"kind"`
	Chain         string `json:"chain"`
	VaultID       string `json:"vault_id"`
	EpochID       string `json:"epoch_id"`
	Status        string `json:"status"`
	ReviewHeight  string `json:"review_height,omitempty"`
	BlocksExit    bool   `json:"blocks_exit"`
	ProtectsStake bool   `json:"protects_stake"`
}
type Pending struct {
	Available      bool   `json:"available"`
	NextNonce      string `json:"next_nonce"`
	FinalizedNonce string `json:"finalized_nonce"`
	Count          int    `json:"count"`
	Full           bool   `json:"full"`
}
type Receipt struct {
	TxID        string `json:"tx_id"`
	State       string `json:"state"`
	Status      string `json:"status,omitempty"`
	BlockHeight string `json:"block_height,omitempty"`
	Error       string `json:"error,omitempty"`
}

type ListItem struct {
	Address          string `json:"address"`
	State            string `json:"state"`
	IsMiner          bool   `json:"is_miner"`
	BLS12381Ready    bool   `json:"bls12381_ready"`
	MinerLocked      string `json:"miner_locked"`
	JoinHeight       string `json:"join_height"`
	ExitHeight       string `json:"exit_height"`
	Kicked           bool   `json:"kicked"`
	Endpoint         string `json:"endpoint,omitempty"`
	RewardAddress    string `json:"reward_address,omitempty"`
	CustodyDutyCount int    `json:"custody_duty_count"`
	HasCustodyDuty   bool   `json:"has_custody_duty"`
}

type ListResult struct {
	SchemaVersion   int        `json:"schema_version"`
	ChainID         string     `json:"chain_id"`
	NodeAddress     string     `json:"node_address"`
	ObservedHeight  string     `json:"observed_height"`
	ObservedBlockID string     `json:"observed_block_id"`
	Consistent      bool       `json:"consistent"`
	State           string     `json:"state"`
	Network         *Network   `json:"network,omitempty"`
	Items           []ListItem `json:"items"`
	NextCursor      string     `json:"next_cursor,omitempty"`
	HasMore         bool       `json:"has_more"`
	ScanTruncated   bool       `json:"scan_truncated"`
	Error           string     `json:"error,omitempty"`
}
