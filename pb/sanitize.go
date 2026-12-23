                 
                                                              
                                                                       
                                                                                      
                                                                        
package pb

import (
	"errors"
	"fmt"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

                        

const (
	MaxStringLen    = 1024                                                                              
	MaxBytesLen     = 128 * 1024                                                                    
	MaxRepeatedLen  = 5000                                               
	MaxMessageDepth = 8                                     
	MaxTotalSize    = 2 << 20                                               
	                                                                                               
	MaxPushQuerySize = MaxTotalSize + (16 << 10)
	                                                                                        
	MaxLocal20EVMRawTxSize = 256
)

                                             

type fieldLimit struct {
	maxBytes    int                                   
	maxRepeated int                                   
}

                                                                                
var overrides = map[string]fieldLimit{
	"pb.WitnessStakeTx.wallet_signature": {maxBytes: 65},
	"pb.PushQuery.container":             {maxBytes: MaxTotalSize},
	"pb.Transaction.evm_raw_tx":          {maxBytes: MaxLocal20EVMRawTxSize},
	                                                                         
	                                                                
	"pb.PushQuery.signature":  {maxBytes: 128},
	"pb.PushQuery.vrf_seed":   {maxBytes: 64},
	"pb.PushQuery.nonce":      {maxBytes: 32},
	"pb.PullQuery.signature":  {maxBytes: 128},
	"pb.PullQuery.vrf_seed":   {maxBytes: 64},
	"pb.PullQuery.nonce":      {maxBytes: 32},
	"pb.Chits.chit_signature": {maxBytes: 128},
	"pb.Chits.query_nonce":    {maxBytes: 32},
	                                
	"pb.Block.body":                  {maxRepeated: 10000},
	"pb.BlockHeader.sampled_reports": {maxRepeated: 256},
	"pb.BlockHeader.offline_reports": {maxRepeated: 256},
	"pb.BlockHeader.online_reports":  {maxRepeated: 256},
	                                                 
	"pb.Block.short_txs": {maxBytes: 512 * 1024},
	                                                                                  
	                                    
	"pb.AcceptedFrontierRequest.nonce":           {maxBytes: 32},
	"pb.AcceptedFrontierRequest.signature":       {maxBytes: 128},
	"pb.AcceptedFrontierResponse.request_digest": {maxBytes: 32},
	"pb.AcceptedFrontierResponse.signature":      {maxBytes: 128},
	                                                             
	"pb.FrostWithdrawSignedTx.signed_package_bytes": {maxBytes: 512 * 1024},
	                                                   
	"pb.FrostWithdrawSignedTx.template_data": {maxBytes: 256 * 1024},
	                                                                   
	"pb.FrostWithdrawSignedTx.withdraw_ids":        {maxRepeated: 500},
	"pb.FrostWithdrawSignedTx.input_sigs":          {maxRepeated: 500},
	"pb.FrostWithdrawSignedTx.script_pubkeys":      {maxRepeated: 500},
	"pb.FrostGuardianSignatureTx.job_id":           {maxBytes: 256},
	"pb.FrostGuardianSignatureTx.template_hash":    {maxBytes: 32},
	"pb.FrostGuardianSignatureTx.signatures":       {maxBytes: 128, maxRepeated: 500},
	"pb.FrostGuardianSignatureState.signatures":    {maxBytes: 128, maxRepeated: 500},
	"pb.FrostWithdrawCancelTx.original_request_tx": {maxBytes: 16 * 1024},
	                                                                         
	                                                                    
	"pb.FrostVaultTransitionSignedTx.template_data":    {maxBytes: 256 * 1024},
	"pb.FrostVaultTransitionSignedTx.raw_tx":           {maxBytes: 512 * 1024},
	"pb.FrostVaultTransitionSignedTx.input_sigs":       {maxRepeated: 500},
	"pb.FrostVaultTransitionSignedTx.script_pubkeys":   {maxRepeated: 500},
	"pb.FrostVaultMigrationState.template_data":        {maxBytes: 256 * 1024},
	"pb.FrostVaultMigrationArchive.input_sigs":         {maxRepeated: 500},
	"pb.FrostVaultMigrationArchive.script_pubkeys":     {maxRepeated: 500},
	"pb.FrostVaultMigrationArchive.raw_tx":             {maxBytes: 512 * 1024},
	"pb.FrostVaultMigrationArchive.signature":          {maxBytes: 128},
	"pb.FrostVaultMigrationArchive.dependency_raw_txs": {maxBytes: 512 * 1024, maxRepeated: 500},
	                        
	"pb.FrostVaultDkgCommitTx.commitment_points":   {maxRepeated: 200},
	"pb.FrostVaultDkgCommitment.commitment_points": {maxRepeated: 200},
	                                                                          
	                                                                   
	"pb.FrostActiveMiners.indices":              {maxRepeated: 175},
	"pb.FrostActiveMiners.addresses":            {maxRepeated: 175},
	"pb.FrostActiveMiners.public_keys":          {maxRepeated: 175},
	"pb.FrostActiveMiners.matured_stakes":       {maxRepeated: 175},
	"pb.FrostActiveMiners.active_since_heights": {maxRepeated: 175},
	                        
	"pb.FrostEnvelope.payload": {maxBytes: 256 * 1024},
	                              
	"pb.WitnessChallengeTx.evidence": {maxBytes: 4096},
	                  
	"pb.RechargeRequest.selected_witnesses": {maxRepeated: 200},
	"pb.RechargeRequest.votes":              {maxRepeated: 200},
	                         
	"pb.BatchGetShortTxRequest.short_hashes": {maxRepeated: 5000},
	                          
	"pb.BatchGetShortTxResponse.transactions": {maxRepeated: 5000},
	                                                                                                             
	"pb.FrostVaultConfig.vault_specs":   {maxRepeated: 16},
	"pb.FrostVaultSpec.guardian_pubkey": {maxBytes: 64},
	"pb.FrostVaultSpec.vault_ref":       {maxBytes: 128},
	                                 
	"pb.GovProposalTx.title":       {maxBytes: 128},
	"pb.GovProposalTx.description": {maxBytes: 1024},
	"pb.GovProposalTx.changes":     {maxRepeated: 32},
	"pb.GovParamChange.key":        {maxBytes: 64},
	"pb.GovParamChange.value":      {maxBytes: 32},
	"pb.GovProposal.title":         {maxBytes: 128},
	"pb.GovProposal.description":   {maxBytes: 1024},
	"pb.GovProposal.changes":       {maxRepeated: 32},
	"pb.GovProposal.status_reason": {maxBytes: 256},
	"pb.GovParams.entries":         {maxRepeated: 64},
	                                                                                          
	"pb.MinerTx.bls12381_public_key":     {maxBytes: 96},
	"pb.MinerTx.bls12381_proof":          {maxBytes: 48},
	"pb.MinerInfoTx.bls12381_public_key": {maxBytes: 96},
	"pb.MinerInfoTx.bls12381_proof":      {maxBytes: 48},
	"pb.CheckpointCertificate.diffs":     {maxRepeated: 10000},
	                                                                
	"pb.HeightResponse.dex_version":                     {maxBytes: 64},
	"pb.HeightResponse.build_commit":                    {maxBytes: 64},
	"pb.HeightResponse.observed_remote_ip":              {maxBytes: 64},
	                                      
	"pb.QueryRelayEnvelope.sender":                      {maxBytes: 128},
	"pb.QueryRelayEnvelope.target":                      {maxBytes: 128},
	"pb.QueryRelayEnvelope.payload":                     {maxBytes: 4096},
	"pb.QueryRelayEnvelope.signature":                   {maxBytes: 128},
	                                 
	"pb.MinerEndpointClaim.miner_address":               {maxBytes: 128},
	"pb.MinerEndpointClaim.new_endpoint":                {maxBytes: 64},
	"pb.MinerEndpointClaim.chain_endpoint":              {maxBytes: 256},
	"pb.MinerEndpointClaim.signature":                   {maxBytes: 128},
	"pb.MinerEndpointChallenge.challenger":              {maxBytes: 128},
	"pb.MinerEndpointChallenge.miner_address":           {maxBytes: 128},
	"pb.MinerEndpointChallenge.target_endpoint":         {maxBytes: 64},
	"pb.MinerEndpointChallenge.nonce":                   {maxBytes: 32},
	"pb.MinerEndpointChallenge.signature":               {maxBytes: 128},
	"pb.MinerEndpointChallengeResponse.challenger":      {maxBytes: 128},
	"pb.MinerEndpointChallengeResponse.miner_address":   {maxBytes: 128},
	"pb.MinerEndpointChallengeResponse.target_endpoint": {maxBytes: 64},
	"pb.MinerEndpointChallengeResponse.nonce":           {maxBytes: 32},
	"pb.MinerEndpointChallengeResponse.signature":       {maxBytes: 128},
	                                                              
	"pb.BaseMessage.signature":          {maxBytes: 4096},
	"pb.PublicKeys.keys":                {maxBytes: 2048, maxRepeated: 8},
	"pb.MinerTx.secp256k1_public_key":   {maxBytes: 33},
	"pb.MinerTx.secp256k1_proof":        {maxBytes: 65},
	                                         
	"pb.SessionCreateTx.session_public_key": {maxBytes: 2048},
	"pb.SessionRecord.session_public_key":   {maxBytes: 2048},
	"pb.SessionCreateTx.allowed_pairs":      {maxBytes: 140, maxRepeated: 32},
	"pb.SessionRecord.allowed_pairs":        {maxBytes: 140, maxRepeated: 32},
	"pb.SessionCreateTx.initial_funds":      {maxRepeated: 16},
	"pb.SessionFundTx.funds":                {maxRepeated: 16},
	"pb.SessionWithdrawTx.funds":            {maxRepeated: 16},
	"pb.SessionTokenAmount.token":           {maxBytes: 80},
	"pb.SessionTokenAmount.amount":          {maxBytes: 64},
	                                               
	"pb.GovProposalTx.oracle_actions":  {maxRepeated: 8},
	"pb.GovProposal.oracle_actions":    {maxRepeated: 8},
	"pb.OracleModule.wasm_bytecode":    {maxBytes: 65536},
	"pb.OracleModule.sha256":           {maxBytes: 32},
	"pb.OracleSource.parse_spec":       {maxBytes: 2048},
	"pb.OracleSource.allowed_hosts":    {maxBytes: 256, maxRepeated: 16},
	"pb.OracleSource.endpoints":        {maxRepeated: 16},
	"pb.OracleSource.underlying_upstreams": {maxBytes: 64, maxRepeated: 32},
	"pb.OracleFeed.source_ids":         {maxBytes: 64, maxRepeated: 32},
	"pb.OracleMarketSchedule.open_windows": {maxRepeated: 16},
	"pb.OracleMarketSchedule.holidays":     {maxRepeated: 64},
	"pb.OracleReportTx.quotes":         {maxRepeated: 128},
}

var ErrDataBloat = errors.New("data bloat rejected")

                                                                   
                                                                                    
func Sanitize(msg proto.Message) error {
	if limit := messageSizeLimit(msg); proto.Size(msg) > limit {
		return fmt.Errorf("%w: total size %d > %d", ErrDataBloat, proto.Size(msg), limit)
	}
	return sanitizeReflect(msg.ProtoReflect(), 0)
}

func sanitizeReflect(m protoreflect.Message, depth int) error {
	if depth > MaxMessageDepth {
		return fmt.Errorf("%w: nesting depth > %d", ErrDataBloat, MaxMessageDepth)
	}
	msgName := string(m.Descriptor().FullName())
	var firstErr error
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		key := msgName + "." + string(fd.Name())
		lim := getLimit(key, fd)

		switch {
		case fd.IsList():
			list := v.List()
			if list.Len() > lim.maxRepeated {
				firstErr = fmt.Errorf("%w: %s repeated len %d > %d", ErrDataBloat, key, list.Len(), lim.maxRepeated)
				return false
			}
			                                           
			if fd.Kind() == protoreflect.MessageKind || fd.Kind() == protoreflect.GroupKind {
				for i := 0; i < list.Len(); i++ {
					if err := sanitizeReflect(list.Get(i).Message(), depth+1); err != nil {
						firstErr = err
						return false
					}
				}
			} else if fd.Kind() == protoreflect.BytesKind {
				for i := 0; i < list.Len(); i++ {
					if len(list.Get(i).Bytes()) > lim.maxBytes {
						firstErr = fmt.Errorf("%w: %s[%d] bytes len %d > %d", ErrDataBloat, key, i, len(list.Get(i).Bytes()), lim.maxBytes)
						return false
					}
				}
			} else if fd.Kind() == protoreflect.StringKind {
				for i := 0; i < list.Len(); i++ {
					if len(list.Get(i).String()) > lim.maxBytes {
						firstErr = fmt.Errorf("%w: %s[%d] string len %d > %d", ErrDataBloat, key, i, len(list.Get(i).String()), lim.maxBytes)
						return false
					}
				}
			}

		case fd.IsMap():
			mp := v.Map()
			if mp.Len() > lim.maxRepeated {
				firstErr = fmt.Errorf("%w: %s map len %d > %d", ErrDataBloat, key, mp.Len(), lim.maxRepeated)
				return false
			}
			if fd.MapValue().Kind() == protoreflect.MessageKind {
				mp.Range(func(_ protoreflect.MapKey, mv protoreflect.Value) bool {
					if err := sanitizeReflect(mv.Message(), depth+1); err != nil {
						firstErr = err
						return false
					}
					return true
				})
				if firstErr != nil {
					return false
				}
			}

		case fd.Kind() == protoreflect.StringKind:
			if len(v.String()) > lim.maxBytes {
				firstErr = fmt.Errorf("%w: %s string len %d > %d", ErrDataBloat, key, len(v.String()), lim.maxBytes)
				return false
			}

		case fd.Kind() == protoreflect.BytesKind:
			if len(v.Bytes()) > lim.maxBytes {
				firstErr = fmt.Errorf("%w: %s bytes len %d > %d", ErrDataBloat, key, len(v.Bytes()), lim.maxBytes)
				return false
			}

		case fd.Kind() == protoreflect.MessageKind || fd.Kind() == protoreflect.GroupKind:
			if err := sanitizeReflect(v.Message(), depth+1); err != nil {
				firstErr = err
				return false
			}
		}
		return true
	})
	return firstErr
}

                                                                  
                                                                               
func UnmarshalSanitize(b []byte, msg proto.Message) error {
	if limit := messageSizeLimit(msg); len(b) > limit {
		return fmt.Errorf("%w: raw size %d > %d", ErrDataBloat, len(b), limit)
	}
	if err := proto.Unmarshal(b, msg); err != nil {
		return err
	}
	return Sanitize(msg)
}

func messageSizeLimit(msg proto.Message) int {
	if _, ok := msg.(*PushQuery); ok {
		return MaxPushQuerySize
	}
	return MaxTotalSize
}

func getLimit(key string, fd protoreflect.FieldDescriptor) fieldLimit {
	if ov, ok := overrides[key]; ok {
		lim := fieldLimit{maxBytes: MaxStringLen, maxRepeated: MaxRepeatedLen}
		if fd.Kind() == protoreflect.BytesKind {
			lim.maxBytes = MaxBytesLen
		}
		if ov.maxBytes > 0 {
			lim.maxBytes = ov.maxBytes
		}
		if ov.maxRepeated > 0 {
			lim.maxRepeated = ov.maxRepeated
		}
		return lim
	}
	               
	switch {
	case fd.Kind() == protoreflect.BytesKind:
		return fieldLimit{maxBytes: MaxBytesLen, maxRepeated: MaxRepeatedLen}
	default:
		return fieldLimit{maxBytes: MaxStringLen, maxRepeated: MaxRepeatedLen}
	}
}
