package txverify

import (
	"bytes"
	"dex/pb"
	"dex/protocol"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

//go:embed local20_wallet_actions.json
var local20WalletActionSchema []byte

                                                                                  
                                                                                
type Local20WalletActionIntent struct {
	Account          string            `json:"account"`
	Action           string            `json:"action"`
	Fields           map[string]string `json:"fields"`
	Nonce            string            `json:"nonce"`
	ValidUntilHeight string            `json:"valid_until_height"`
}

type walletActionSpec struct {
	Oneof       string      `json:"oneof"`
	PrimaryType string      `json:"primaryType"`
	OwnerPath   string      `json:"ownerPath"`
	Fields      [][4]string `json:"fields"`
}

type actionFieldPath []protoreflect.FieldDescriptor

type walletActionField struct {
	name  string
	kind  string
	paths []actionFieldPath
}

type walletAction struct {
	name     string
	oneof    protoreflect.FieldDescriptor
	base     protoreflect.FieldDescriptor
	owner    actionFieldPath
	typeHash common.Hash
	fields   []walletActionField
}

var (
	walletActions           map[string]*walletAction
	walletActionsByField    map[protoreflect.FieldNumber]*walletAction
	legacyIssueWalletAction *walletAction
	walletActionFee         = strconv.FormatInt(protocol.MinRuntimeFeeRaw, 10)
	walletActionFeeHash     = crypto.Keccak256Hash([]byte(witnessFBUnits(walletActionFee)))
)

func init() {
	var specs map[string]walletActionSpec
	if err := json.Unmarshal(local20WalletActionSchema, &specs); err != nil {
		panic(err)
	}
	walletActions = make(map[string]*walletAction, len(specs))
	walletActionsByField = make(map[protoreflect.FieldNumber]*walletAction, len(specs))
	anyTx := (&pb.AnyTx{}).ProtoReflect().Descriptor()
	types := make(map[string]bool, len(specs))
	for name, spec := range specs {
		variant := anyTx.Fields().ByName(protoreflect.Name(spec.Oneof))
		if variant == nil || variant.ContainingOneof() == nil || variant.Message() == nil ||
			spec.PrimaryType == "" || types[spec.PrimaryType] || walletActionsByField[variant.Number()] != nil {
			panic("invalid wallet action schema: " + name)
		}
		types[spec.PrimaryType] = true
		body := variant.Message()
		action := &walletAction{name: name, oneof: variant, base: body.Fields().ByName("base")}
		if spec.OwnerPath != "" {
			action.owner = compileActionPath(body, spec.OwnerPath, "string")
			if action.owner[len(action.owner)-1].Kind() != protoreflect.StringKind {
				panic("invalid wallet action owner: " + name)
			}
		}
		fields := []string{"address account", "string feeFB", "uint64 nonce", "uint64 validUntilHeight"}
		seen := map[string]bool{"account": true, "feeFB": true, "nonce": true, "validUntilHeight": true}
		mapped := map[string]bool{"base": true}
		if spec.OwnerPath != "" {
			mapped[spec.OwnerPath] = true
		}
		for _, field := range spec.Fields {
			key, target, kind := field[0], field[1], field[2]
			displayName := key
			if kind == "fb" {
				displayName += "FB"
			}
			if key == "" || seen[displayName] {
				panic("duplicate wallet action field: " + name + "." + key)
			}
			seen[displayName] = true
			f := walletActionField{name: key, kind: kind}
			for _, targetPath := range strings.Split(target, "+") {
				if mapped[targetPath] || strings.HasPrefix(targetPath, "base.") {
					panic("duplicate wallet action target: " + name + "." + targetPath)
				}
				mapped[targetPath] = true
				path := compileActionPath(body, targetPath, kind)
				if _, err := f.parse(path[len(path)-1], field[3]); err != nil && kind != "positiveUint" {
					panic(fmt.Sprintf("invalid wallet action field %s.%s: %v", name, key, err))
				}
				f.paths = append(f.paths, path)
			}
			action.fields = append(action.fields, f)
			fields = append(fields, "string "+displayName)
		}
		action.typeHash = crypto.Keccak256Hash([]byte(spec.PrimaryType + "(" + strings.Join(fields, ",") + ")"))
		walletActions[name] = action
		walletActionsByField[variant.Number()] = action
	}
	                                                                         
	                                                                           
	issue := walletActions["issue_token"]
	legacyIssueWalletAction = &walletAction{name: issue.name, oneof: issue.oneof, base: issue.base,
		fields:   append([]walletActionField(nil), issue.fields[:4]...),
		typeHash: crypto.Keccak256Hash([]byte("IssueToken(address account,string feeFB,uint64 nonce,uint64 validUntilHeight,string totalSupply,string canMint,string canFreeze,string canBurn)"))}
}

func compileActionPath(message protoreflect.MessageDescriptor, path, kind string) actionFieldPath {
	parts := strings.Split(path, ".")
	result := make(actionFieldPath, 0, len(parts))
	for i, part := range parts {
		if message == nil {
			panic("invalid wallet action path: " + path)
		}
		field := message.Fields().ByName(protoreflect.Name(part))
		isFinalList := i == len(parts)-1 && (kind == "csv" || kind == "funds")
		if field == nil || field.IsMap() || (field.IsList() && !isFinalList) {
			panic("invalid wallet action path: " + path)
		}
		result = append(result, field)
		if !field.IsList() {
			message = field.Message()
		} else {
			message = nil
		}
	}
	return result
}

func (p actionFieldPath) set(message protoreflect.Message, value protoreflect.Value) {
	for _, field := range p[:len(p)-1] {
		message = message.Mutable(field).Message()
	}
	message.Set(p[len(p)-1], value)
}

func (p actionFieldPath) setList(message protoreflect.Message, kind, raw string) error {
	for _, field := range p[:len(p)-1] {
		message = message.Mutable(field).Message()
	}
	fd := p[len(p)-1]
	list := message.Mutable(fd).List()
	list.Truncate(0)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	switch kind {
	case "csv":
		if len(parts) > protocol.MaxSessionAllowedPairs {
			return fmt.Errorf("too many list items")
		}
		for _, item := range parts {
			if item == "" || strings.TrimSpace(item) != item {
				return fmt.Errorf("invalid csv item")
			}
			list.Append(protoreflect.ValueOfString(item))
		}
		return nil
	case "funds":
		if len(parts) > protocol.MaxSessionFundsPerTx {
			return fmt.Errorf("too many fund items")
		}
		for _, item := range parts {
			tok, amt, ok := strings.Cut(item, ":")
			if !ok || tok == "" || !validWalletAmount(amt) || strings.Contains(amt, ":") {
				return fmt.Errorf("invalid fund entry %q", item)
			}
			elem := list.NewElement()
			m := elem.Message()
			m.Set(m.Descriptor().Fields().ByName("token"), protoreflect.ValueOfString(tok))
			m.Set(m.Descriptor().Fields().ByName("amount"), protoreflect.ValueOfString(amt))
			list.Append(elem)
		}
		return nil
	default:
		return fmt.Errorf("unsupported list kind %s", kind)
	}
}

func (p actionFieldPath) get(message protoreflect.Message) protoreflect.Value {
	for _, field := range p[:len(p)-1] {
		message = message.Get(field).Message()
	}
	return message.Get(p[len(p)-1])
}

func (f walletActionField) maxLen() int {
	switch f.name {
	case "evidence":
		return 4096
	case "sessionPubKey":
		return 4098                             
	case "allowedPairs":
		return 4608               
	case "initialFunds", "funds":
		return 2560               
	default:
		return pb.MaxStringLen
	}
}

func (f walletActionField) parse(field protoreflect.FieldDescriptor, value string) (protoreflect.Value, error) {
	if len(value) > f.maxLen() || !utf8.ValidString(value) {
		return protoreflect.Value{}, fmt.Errorf("invalid parameter size or encoding")
	}
	switch f.kind {
	case "csv":
		if field.IsList() && field.Kind() == protoreflect.StringKind {
			return protoreflect.ValueOfString(value), nil
		}
	case "funds":
		if field.IsList() && field.Kind() == protoreflect.MessageKind {
			return protoreflect.ValueOfString(value), nil
		}
	case "string", "fb":
		if field.Kind() == protoreflect.StringKind {
			if f.kind == "fb" && (len(value) == 0 || len(value) > 78 || !canonicalDigits(value)) {
				break
			}
			return protoreflect.ValueOfString(value), nil
		}
	case "bool":
		if field.Kind() == protoreflect.BoolKind && (value == "true" || value == "false") {
			return protoreflect.ValueOfBool(value == "true"), nil
		}
	case "enum", "vote":
		if field.Kind() == protoreflect.EnumKind {
			if f.kind == "vote" {
				value = "VOTE_" + value
			}
			if enum := field.Enum().Values().ByName(protoreflect.Name(value)); enum != nil {
				return protoreflect.ValueOfEnum(enum.Number()), nil
			}
		}
	case "uint", "positiveUint":
		number, err := strconv.ParseUint(value, 10, 64)
		if err == nil && strconv.FormatUint(number, 10) == value && (number != 0 || f.kind != "positiveUint") {
			switch field.Kind() {
			case protoreflect.Uint32Kind:
				if number <= math.MaxUint32 {
					return protoreflect.ValueOfUint32(uint32(number)), nil
				}
			case protoreflect.Uint64Kind:
				return protoreflect.ValueOfUint64(number), nil
			}
		}
	case "futureSide":
		if field.Kind() == protoreflect.Int32Kind {
			switch value {
			case "BUY":
				return protoreflect.ValueOfInt32(1), nil
			case "SELL":
				return protoreflect.ValueOfInt32(2), nil
			}
		}
	case "hex":
		if field.Kind() == protoreflect.BytesKind && strings.HasPrefix(value, "0x") {
			decoded, err := hex.DecodeString(value[2:])
			if err == nil && hex.EncodeToString(decoded) == value[2:] {
				return protoreflect.ValueOfBytes(decoded), nil
			}
		}
	}
	return protoreflect.Value{}, fmt.Errorf("invalid %s parameter %s", f.kind, f.name)
}

func canonicalDigits(value string) bool {
	if len(value) > 1 && value[0] == '0' {
		return false
	}
	for _, digit := range value {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

                                                                                
func validWalletAmount(raw string) bool {
	if len(raw) == 0 || len(raw) > 78 || raw[0] == '0' || !canonicalDigits(raw) {
		return false
	}
	amount, ok := new(big.Int).SetString(raw, 10)
	return ok && amount.BitLen() <= 256
}

func (f walletActionField) read(body protoreflect.Message) string {
	path := f.paths[0]
	value := path.get(body)
	switch f.kind {
	case "bool":
		return strconv.FormatBool(value.Bool())
	case "uint", "positiveUint":
		return strconv.FormatUint(value.Uint(), 10)
	case "enum", "vote":
		if enum := path[len(path)-1].Enum().Values().ByNumber(value.Enum()); enum != nil {
			return strings.TrimPrefix(string(enum.Name()), mapVotePrefix(f.kind))
		}
		return ""
	case "futureSide":
		if value.Int() == 1 {
			return "BUY"
		}
		if value.Int() == 2 {
			return "SELL"
		}
		return ""
	case "hex":
		return "0x" + hex.EncodeToString(value.Bytes())
	case "csv":
		list := value.List()
		out := make([]string, list.Len())
		for i := 0; i < list.Len(); i++ {
			out[i] = list.Get(i).String()
		}
		return strings.Join(out, ",")
	case "funds":
		list := value.List()
		out := make([]string, list.Len())
		for i := 0; i < list.Len(); i++ {
			m := list.Get(i).Message()
			tok := m.Get(m.Descriptor().Fields().ByName("token")).String()
			amt := m.Get(m.Descriptor().Fields().ByName("amount")).String()
			out[i] = tok + ":" + amt
		}
		return strings.Join(out, ",")
	default:
		return value.String()
	}
}

func mapVotePrefix(kind string) string {
	if kind == "vote" {
		return "VOTE_"
	}
	return ""
}

func walletActionUint(text string) (uint64, bool) {
	value, err := strconv.ParseUint(text, 10, 64)
	return value, err == nil && strconv.FormatUint(value, 10) == text
}

func projectWalletAction(chainID uint64, intent Local20WalletActionIntent) (*pb.AnyTx, common.Hash, error) {
	action := walletActions[intent.Action]
	return projectWalletActionWithSpec(chainID, intent, action, protocol.V11ActivationHeight(chainID) > 0)
}

func projectWalletActionWithSpec(chainID uint64, intent Local20WalletActionIntent, action *walletAction, v11Active bool) (*pb.AnyTx, common.Hash, error) {
	domainHash, err := walletDomainHash(chainID)
	if err != nil {
		return nil, common.Hash{}, err
	}
	if action == nil || len(intent.Fields) != len(action.fields) {
		return nil, common.Hash{}, fmt.Errorf("invalid or unsupported wallet action")
	}
	if !protocol.IsCanonicalEVMAddress(intent.Account) {
		return nil, common.Hash{}, fmt.Errorf("invalid wallet account")
	}
	nonce, validNonce := walletActionUint(intent.Nonce)
	until, validUntil := walletActionUint(intent.ValidUntilHeight)
	if !validNonce || nonce == math.MaxUint64 || !validUntil || until == 0 {
		return nil, common.Hash{}, fmt.Errorf("invalid wallet action nonce or expiry")
	}
	tx := &pb.AnyTx{}
	message := tx.ProtoReflect()
	body := message.Mutable(action.oneof).Message()
	base := &pb.BaseMessage{
		FromAddress: intent.Account, Fee: walletActionFee, ChainId: chainID,
		Nonce: nonce, WalletValidUntilHeight: until,
	}
	body.Set(action.base, protoreflect.ValueOfMessage(base.ProtoReflect()))
	if !pb.TxRequiresAccountNonce(tx) && nonce != 0 {
		return nil, common.Hash{}, fmt.Errorf("wallet vote must use nonce zero")
	}
	if len(action.owner) > 0 {
		action.owner.set(body, protoreflect.ValueOfString(intent.Account))
	}
	encoded := make([]byte, 32*(5+len(action.fields)))
	copy(encoded[0:32], action.typeHash[:])
	address := common.HexToAddress(intent.Account)
	copy(encoded[44:64], address[:])
	copy(encoded[64:96], walletActionFeeHash[:])
	binary.BigEndian.PutUint64(encoded[120:128], nonce)
	binary.BigEndian.PutUint64(encoded[152:160], until)
	for index, field := range action.fields {
		value, present := intent.Fields[field.name]
		if !present {
			return nil, common.Hash{}, fmt.Errorf("missing wallet parameter %s", field.name)
		}
		for _, path := range field.paths {
			if field.kind == "csv" || field.kind == "funds" {
				if _, err := field.parse(path[len(path)-1], value); err != nil {
					return nil, common.Hash{}, err
				}
				if err := path.setList(body, field.kind, value); err != nil {
					return nil, common.Hash{}, err
				}
				continue
			}
			parsed, err := field.parse(path[len(path)-1], value)
			if err != nil {
				return nil, common.Hash{}, err
			}
			path.set(body, parsed)
		}
		if field.kind == "fb" {
			value = witnessFBUnits(value)
		}
		hash := crypto.Keccak256Hash([]byte(value))
		copy(encoded[(5+index)*32:], hash[:])
	}
	if err := validateAccountDestination(tx, v11Active); err != nil {
		return nil, common.Hash{}, err
	}
	if !v11Active && (isV11OnlyTransaction(tx) || protocol.IsCanonicalPQAddress(intent.Account)) {
		return nil, common.Hash{}, fmt.Errorf("v1.1 features are not active at this chain or block height")
	}
	if err := validateAssetReferences(tx, v11Active); err != nil {
		return nil, common.Hash{}, err
	}
	if transfer := tx.GetTransaction(); transfer != nil && !validWalletAmount(transfer.Amount) {
		return nil, common.Hash{}, fmt.Errorf("transfer amount must be a positive integer in smallest units")
	}
	if err := validateWalletWitnessVoteEvidence(tx.GetWitnessVoteTx()); err != nil {
		return nil, common.Hash{}, err
	}
	if issue := tx.GetIssueTokenTx(); issue != nil {
		if action != legacyIssueWalletAction {
			if err := pb.ValidateIssueTokenMetadata(issue.Metadata); err != nil {
				return nil, common.Hash{}, err
			}
		}
		base.TxId = tx.GenerateTxID()
		if err := validateIssuanceID(base.TxId); err != nil {
			return nil, common.Hash{}, err
		}
	}
	structHash := crypto.Keccak256Hash(encoded)
	digest := crypto.Keccak256Hash([]byte{0x19, 0x01}, domainHash[:], structHash[:])
	return tx, digest, nil
}

func validateWalletWitnessVoteEvidence(voteTx *pb.WitnessVoteTx) error {
	if voteTx == nil || voteTx.Vote == nil {
		return nil
	}
	v := voteTx.Vote
	if v.VoteType == pb.WitnessVoteType_VOTE_PASS {
		return protocol.ValidateRechargeEvidenceShape(v.RechargeBlockHeight, v.RechargeBlockHash, v.ReferenceBlockHeight, v.ReferenceBlockHash)
	}
	if v.RechargeBlockHeight != 0 || v.RechargeBlockHash != "" || v.ReferenceBlockHeight != 0 || v.ReferenceBlockHash != "" {
		return fmt.Errorf("non-PASS wallet witness votes must leave external block evidence empty")
	}
	return nil
}

                                                                                                 
func Local20WalletActionDigest(intent Local20WalletActionIntent) (common.Hash, error) {
	return WalletActionDigestForChain(Local20EVMChainID, intent)
}

                                                                                                      
func WalletActionDigestForChain(chainID uint64, intent Local20WalletActionIntent) (common.Hash, error) {
	_, digest, err := projectWalletAction(chainID, intent)
	return digest, err
}

                                                                            
                                                                               
func Local20WalletActionRequiresNonce(name string) (bool, error) {
	action := walletActions[name]
	if action == nil {
		return false, fmt.Errorf("unsupported wallet action")
	}
	tx := &pb.AnyTx{}
	tx.ProtoReflect().Mutable(action.oneof)
	return pb.TxRequiresAccountNonce(tx), nil
}

                                                                                              
func BuildLocal20WalletAction(intent Local20WalletActionIntent, signature []byte) (*pb.AnyTx, error) {
	return BuildWalletActionForChain(Local20EVMChainID, intent, signature)
}

                                                                                        
                                                           
func BuildWalletActionForChain(chainID uint64, intent Local20WalletActionIntent, signature []byte) (*pb.AnyTx, error) {
	return buildWalletActionWithSpec(chainID, intent, signature, walletActions[intent.Action], protocol.V11ActivationHeight(chainID) > 0)
}

                                                                                                                 
func BuildWalletActionForChainAtHeight(chainID, blockHeight uint64, intent Local20WalletActionIntent, signature []byte) (*pb.AnyTx, error) {
	return buildWalletActionWithSpec(chainID, intent, signature, walletActions[intent.Action], protocol.V11Active(chainID, blockHeight))
}

func buildWalletActionWithSpec(chainID uint64, intent Local20WalletActionIntent, signature []byte, action *walletAction, v11Active bool) (*pb.AnyTx, error) {
	tx, digest, err := projectWalletActionWithSpec(chainID, intent, action, v11Active)
	if err != nil {
		return nil, err
	}
	if len(signature) != 65 || (signature[64] != 27 && signature[64] != 28) {
		return nil, fmt.Errorf("invalid typed wallet signature encoding")
	}
	sig := bytes.Clone(signature)
	sig[64] -= 27
	if !crypto.ValidateSignatureValues(sig[64], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:64]), true) {
		return nil, fmt.Errorf("noncanonical typed wallet signature")
	}
	publicKey, err := crypto.SigToPub(digest[:], sig)
	if err != nil || crypto.PubkeyToAddress(*publicKey) != common.HexToAddress(intent.Account) {
		return nil, fmt.Errorf("wallet signature does not authorize this action")
	}
	base := tx.GetBase()
	base.Signature = bytes.Clone(signature)
	if base.TxId == "" {
		base.TxId = tx.GenerateTxID()
	}
	return tx, nil
}

func verifyLocal20WalletAction(tx *pb.AnyTx, expectedChainID uint64, legacyMetadata, v11Active bool) error {
	if !protocol.ExternalWalletActive(expectedChainID) {
		return fmt.Errorf("typed wallet action is not active for chain %d", expectedChainID)
	}
	message := tx.ProtoReflect()
	variant := message.WhichOneof(message.Descriptor().Oneofs().ByName("content"))
	action := walletActionsByField[variant.Number()]
	if action == nil {
		return fmt.Errorf("transaction does not support typed wallet authorization")
	}
	if legacyMetadata && tx.GetIssueTokenTx() != nil {
		action = legacyIssueWalletAction
	}
	body := message.Get(variant).Message()
	fields := make(map[string]string, len(action.fields))
	for _, field := range action.fields {
		fields[field.name] = field.read(body)
	}
	base := tx.GetBase()
	projected, err := buildWalletActionWithSpec(expectedChainID, Local20WalletActionIntent{
		Account: base.FromAddress, Action: action.name, Fields: fields,
		Nonce: strconv.FormatUint(base.Nonce, 10), ValidUntilHeight: strconv.FormatUint(base.WalletValidUntilHeight, 10),
	}, base.Signature, action, v11Active)
	if err != nil {
		return err
	}
	projected.GetBase().Status = base.Status
	projected.GetBase().ExecutedHeight = base.ExecutedHeight
	projected.GetBase().StatusText = base.StatusText
	if !proto.Equal(tx, projected) {
		return fmt.Errorf("wallet transaction does not match the signed action")
	}
	return nil
}
