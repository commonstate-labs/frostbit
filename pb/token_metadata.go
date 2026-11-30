package pb

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"
)

const (
	TokenMetadataVersion  uint32 = 1
	MaxTokenMetadataBytes        = 1800
)

                                                                              
                                                                       
func ValidateTokenMetadata(meta *TokenMetadata) error {
	if meta == nil || meta.Version != TokenMetadataVersion {
		return fmt.Errorf("token metadata version must be 1")
	}
	if len(meta.ProtoReflect().GetUnknown()) != 0 {
		return fmt.Errorf("token metadata contains unknown fields")
	}
	if meta.Decimals == nil || *meta.Decimals > 18 {
		return fmt.Errorf("token metadata decimals must be present and between 0 and 18")
	}
	if len(meta.Name) == 0 || len(meta.Name) > 128 || !utf8.ValidString(meta.Name) {
		return fmt.Errorf("token metadata name must be valid UTF-8 of 1..128 bytes")
	}
	for _, char := range meta.Name {
		if unicode.IsControl(char) {
			return fmt.Errorf("token metadata name contains control characters")
		}
	}
	if len(meta.Symbol) == 0 || len(meta.Symbol) > 32 {
		return fmt.Errorf("token metadata symbol must have 1..32 ASCII bytes")
	}
	for index, char := range []byte(meta.Symbol) {
		if char >= 'A' && char <= 'Z' || char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || index > 0 && (char == '.' || char == '_' || char == '-') {
			continue
		}
		return fmt.Errorf("token metadata symbol has invalid characters")
	}
	if len(meta.Description) > 1024 || !utf8.ValidString(meta.Description) {
		return fmt.Errorf("token metadata description must be valid UTF-8 of at most 1024 bytes")
	}
	for _, char := range meta.Description {
		if unicode.IsControl(char) && char != '\n' && char != '\t' {
			return fmt.Errorf("token metadata description contains control characters")
		}
	}
	if len(meta.IconUri) > 512 || !utf8.ValidString(meta.IconUri) {
		return fmt.Errorf("token metadata icon URI must be valid UTF-8 of at most 512 bytes")
	}
	if (meta.IconUri == "") != (len(meta.IconSha256) == 0) || len(meta.IconSha256) != 0 && len(meta.IconSha256) != 32 {
		return fmt.Errorf("token metadata icon URI and 32-byte SHA-256 must be supplied together")
	}
	if meta.IconUri != "" {
		if !validTokenMetadataIconURI(meta.IconUri) {
			return fmt.Errorf("token metadata icon URI must be a canonical HTTPS URL")
		}
	}
	if proto.Size(meta) > MaxTokenMetadataBytes {
		return fmt.Errorf("token metadata exceeds %d serialized bytes", MaxTokenMetadataBytes)
	}
	return nil
}

                                                                               
                                                                           
                                                                              
func ValidateIssueTokenMetadata(meta *TokenMetadata) error {
	if err := ValidateTokenMetadata(meta); err != nil {
		return err
	}
	if strings.TrimFunc(meta.Description, func(r rune) bool { return unicode.IsSpace(r) || r == '\uFEFF' }) == "" {
		return fmt.Errorf("token description is required and must contain non-whitespace text")
	}
	if meta.IconUri == "" {
		return fmt.Errorf("token icon URI is required")
	}
	return nil
}

                                                                           
                                                                            
                                                                            
func validTokenMetadataIconURI(uri string) bool {
	if len(uri) > 512 || !utf8.ValidString(uri) || !strings.HasPrefix(uri, "https://") || strings.ContainsAny(uri, "@\\#") {
		return false
	}
	for _, char := range uri {
		if char <= 0x1f || char >= 0x7f && char <= 0x9f || unicode.Is(unicode.White_Space, char) || char == '\ufeff' {
			return false
		}
	}
	rest := uri[len("https://"):]
	authorityEnd := strings.IndexAny(rest, "/?")
	if authorityEnd == -1 {
		authorityEnd = len(rest)
	}
	authority, suffix := rest[:authorityEnd], rest[authorityEnd:]
	if authority == "" {
		return false
	}
	for index := range authority {
		if authority[index] > 0x7f || authority[index] == '%' {
			return false
		}
	}
	for index := 0; index < len(suffix); index++ {
		if suffix[index] == '%' {
			if index+2 >= len(suffix) || !metadataASCIIHex(suffix[index+1]) || !metadataASCIIHex(suffix[index+2]) {
				return false
			}
			index += 2
		}
	}
	var host, port string
	if authority[0] == '[' {
		end := strings.IndexByte(authority, ']')
		if end < 0 || !validMetadataIPv6(authority[1:end]) {
			return false
		}
		if end+1 == len(authority) {
			return true
		}
		if authority[end+1] != ':' {
			return false
		}
		port = authority[end+2:]
	} else {
		host = authority
		if colon := strings.IndexByte(authority, ':'); colon >= 0 {
			host, port = authority[:colon], authority[colon+1:]
			if !validMetadataHost(host) {
				return false
			}
		} else {
			return validMetadataHost(host)
		}
	}
	if len(port) == 0 || len(port) > 5 || port[0] == '0' {
		return false
	}
	for index := range port {
		if port[index] < '0' || port[index] > '9' {
			return false
		}
	}
	number, err := strconv.ParseUint(port, 10, 16)
	return err == nil && number > 0
}

func metadataASCIIAlpha(char byte) bool {
	return char >= 'A' && char <= 'Z' || char >= 'a' && char <= 'z'
}

func metadataASCIIAlnum(char byte) bool {
	return metadataASCIIAlpha(char) || char >= '0' && char <= '9'
}

func metadataASCIIHex(char byte) bool {
	return char >= '0' && char <= '9' || char >= 'A' && char <= 'F' || char >= 'a' && char <= 'f'
}

func validMetadataHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	labels := strings.Split(host, ".")
	onlyIPv4Chars := true
	for index := range host {
		if (host[index] < '0' || host[index] > '9') && host[index] != '.' {
			onlyIPv4Chars = false
			break
		}
	}
	if onlyIPv4Chars {
		if len(labels) != 4 {
			return false
		}
		for _, octet := range labels {
			if len(octet) == 0 || len(octet) > 3 || len(octet) > 1 && octet[0] == '0' {
				return false
			}
			if _, err := strconv.ParseUint(octet, 10, 8); err != nil {
				return false
			}
		}
		return true
	}
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || !metadataASCIIAlnum(label[0]) || !metadataASCIIAlnum(label[len(label)-1]) {
			return false
		}
		for index := range label {
			if !metadataASCIIAlnum(label[index]) && label[index] != '-' {
				return false
			}
		}
	}
	return metadataASCIIAlpha(labels[len(labels)-1][0])
}

func validMetadataIPv6(host string) bool {
	                                                                            
	countGroups := func(part string) (int, bool) {
		if part == "" {
			return 0, true
		}
		groups := strings.Split(part, ":")
		for _, group := range groups {
			if len(group) == 0 || len(group) > 4 {
				return 0, false
			}
			for index := range group {
				if !metadataASCIIHex(group[index]) {
					return 0, false
				}
			}
		}
		return len(groups), true
	}
	if at := strings.Index(host, "::"); at >= 0 {
		left, leftOK := countGroups(host[:at])
		right, rightOK := countGroups(host[at+2:])
		return leftOK && rightOK && left+right < 8
	}
	groups, ok := countGroups(host)
	return ok && groups == 8
}
