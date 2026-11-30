package pb

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
)

func TestTokenMetadataURISharedFixtures(t *testing.T) {
	raw, err := os.ReadFile("../shared/tokenMetadataUriCases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name  string `json:"name"`
		URI   string `json:"uri"`
		Valid bool   `json:"valid"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 130 {
		t.Fatalf("shared URI coverage unexpectedly shrank: %d cases", len(cases))
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			if valid := validTokenMetadataIconURI(tc.URI); valid != tc.Valid {
				t.Fatalf("lexical URI accepted=%t want=%t uri=%q", valid, tc.Valid, tc.URI)
			}
			meta := validTokenMetadataFixture()
			meta.IconUri, meta.IconSha256 = tc.URI, make([]byte, 32)
			if err := ValidateTokenMetadata(meta); (err == nil) != tc.Valid {
				t.Fatalf("metadata valid=%t want=%t uri=%q err=%v", err == nil, tc.Valid, tc.URI, err)
			}
			if meta.IconUri != tc.URI {
				t.Fatal("validation changed signed URI text")
			}
		})
	}
	invalidUTF8 := "https://example.com/" + string([]byte{0xff})
	if validTokenMetadataIconURI(invalidUTF8) {
		t.Fatal("invalid UTF-8 URI accepted")
	}
}

func validTokenMetadataFixture() *TokenMetadata {
	return &TokenMetadata{Version: 1, Name: "A token", Symbol: "TKN", Decimals: proto.Uint32(0)}
}

func TestIssueTokenMetadataRequiredFields(t *testing.T) {
	for _, tc := range []struct {
		name        string
		description string
		iconURI     string
		valid       bool
	}{
		{"complete", "Token description", "https://example.com/token.png", true},
		{"preserve signed whitespace", " \uFEFF\tToken description\n ", "https://example.com/token.png", true},
		{"empty description", "", "https://example.com/token.png", false},
		{"ASCII whitespace description", " \t\n", "https://example.com/token.png", false},
		{"Unicode whitespace description", "\u00A0\u1680\u2000\u2028\u2029\u202F\u205F\u3000", "https://example.com/token.png", false},
		{"BOM description", "\uFEFF", "https://example.com/token.png", false},
		{"mixed blank description", " \uFEFF\u3000\t\n", "https://example.com/token.png", false},
		{"missing icon", "Token description", "", false},
		{"historical optional fields", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta := validTokenMetadataFixture()
			meta.Description, meta.IconUri = tc.description, tc.iconURI
			if tc.iconURI != "" {
				meta.IconSha256 = make([]byte, 32)
			}
			before := proto.Clone(meta).(*TokenMetadata)
			if err := ValidateTokenMetadata(meta); err != nil {
				t.Fatalf("generic historical metadata rule changed: %v", err)
			}
			if err := ValidateIssueTokenMetadata(meta); (err == nil) != tc.valid {
				t.Fatalf("issue valid=%t want=%t err=%v", err == nil, tc.valid, err)
			}
			if !proto.Equal(meta, before) {
				t.Fatal("issue validation mutated signed metadata")
			}
		})
	}
	if err := ValidateIssueTokenMetadata(nil); err == nil {
		t.Fatal("accepted missing issue metadata")
	}
	meta := validTokenMetadataFixture()
	meta.Description, meta.IconUri = "Token description", "https://example.com/token.png"
	if err := ValidateIssueTokenMetadata(meta); err == nil {
		t.Fatal("issue validation bypassed generic digest pairing")
	}
}

func TestTokenMetadataBoundaryAndURIValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*TokenMetadata)
		valid  bool
	}{
		{"zero decimals", func(*TokenMetadata) {}, true},
		{"max decimals", func(m *TokenMetadata) { m.Decimals = proto.Uint32(18) }, true},
		{"missing decimals", func(m *TokenMetadata) { m.Decimals = nil }, false},
		{"excess decimals", func(m *TokenMetadata) { m.Decimals = proto.Uint32(19) }, false},
		{"version", func(m *TokenMetadata) { m.Version = 2 }, false},
		{"empty name", func(m *TokenMetadata) { m.Name = "" }, false},
		{"name 128", func(m *TokenMetadata) { m.Name = strings.Repeat("é", 64) }, true},
		{"name 129", func(m *TokenMetadata) { m.Name = strings.Repeat("a", 129) }, false},
		{"invalid name encoding", func(m *TokenMetadata) { m.Name = string([]byte{0xff}) }, false},
		{"name control", func(m *TokenMetadata) { m.Name = "a\nb" }, false},
		{"name C1 control", func(m *TokenMetadata) { m.Name = "a\u0085b" }, false},
		{"symbol 32", func(m *TokenMetadata) { m.Symbol = "A" + strings.Repeat("._-", 10) + "0" }, true},
		{"symbol 33", func(m *TokenMetadata) { m.Symbol = strings.Repeat("a", 33) }, false},
		{"symbol unicode", func(m *TokenMetadata) { m.Symbol = "币" }, false},
		{"symbol start", func(m *TokenMetadata) { m.Symbol = ".A" }, false},
		{"description 1024", func(m *TokenMetadata) { m.Description = strings.Repeat("a", 1024) }, true},
		{"description 1025", func(m *TokenMetadata) { m.Description = strings.Repeat("a", 1025) }, false},
		{"invalid description encoding", func(m *TokenMetadata) { m.Description = string([]byte{0xff}) }, false},
		{"description LF and tab", func(m *TokenMetadata) { m.Description = "line\n\tline" }, true},
		{"description CR", func(m *TokenMetadata) { m.Description = "a\rb" }, false},
		{"description control", func(m *TokenMetadata) { m.Description = "a\x00b" }, false},
		{"https", func(m *TokenMetadata) {
			m.IconUri = "https://example.com/icon.png?v=2"
			m.IconSha256 = make([]byte, 32)
		}, true},
		{"URI 512", func(m *TokenMetadata) {
			m.IconUri = "https://example.com/" + strings.Repeat("a", 492)
			m.IconSha256 = make([]byte, 32)
		}, true},
		{"URI 513", func(m *TokenMetadata) {
			m.IconUri = "https://example.com/" + strings.Repeat("a", 493)
			m.IconSha256 = make([]byte, 32)
		}, false},
		{"missing digest", func(m *TokenMetadata) { m.IconUri = "https://example.com/a" }, false},
		{"port 65535", func(m *TokenMetadata) { m.IconUri = "https://example.com:65535/a"; m.IconSha256 = make([]byte, 32) }, true},
		{"port 65536", func(m *TokenMetadata) { m.IconUri = "https://example.com:65536/a"; m.IconSha256 = make([]byte, 32) }, false},
		{"missing URI", func(m *TokenMetadata) { m.IconSha256 = make([]byte, 32) }, false},
		{"short digest", func(m *TokenMetadata) { m.IconUri = "https://example.com/a"; m.IconSha256 = make([]byte, 31) }, false},
		{"long digest", func(m *TokenMetadata) { m.IconUri = "https://example.com/a"; m.IconSha256 = make([]byte, 33) }, false},
		{"unknown protobuf field", func(m *TokenMetadata) { m.ProtoReflect().SetUnknown([]byte{0x40, 0x01}) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := validTokenMetadataFixture()
			tc.change(m)
			if err := ValidateTokenMetadata(m); (err == nil) != tc.valid {
				t.Fatalf("valid=%t err=%v", tc.valid, err)
			}
		})
	}
	for _, uri := range []string{"javascript:alert(1)", "data:image/png;base64,eA==", "file:///a", "blob:https://example.com/id", "vbscript:alert(1)", "http://example.com/a", "ipfs://cid", "//example.com/a", "https:///a", "https://u:p@example.test/a", "https://example.com/a#x", "https://example.com/a#", "https://example.com/a\\b", "https://example.com/a b", "https://example.com/a\nb", "https://example.com/a\x00b", "https://example.com/a\u00a0b"} {
		m := validTokenMetadataFixture()
		m.IconUri = uri
		m.IconSha256 = make([]byte, 32)
		if err := ValidateTokenMetadata(m); err == nil {
			t.Errorf("accepted unsafe URI %q", uri)
		}
	}
	if err := ValidateTokenMetadata(nil); err == nil {
		t.Fatal("accepted missing metadata")
	}
}

func TestTokenMetadataPresenceAndRawAmounts(t *testing.T) {
	m := validTokenMetadataFixture()
	token := &Token{Address: "id", TotalSupply: "12345678901234567890", Metadata: m}
	raw, err := proto.Marshal(token)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Token
	if err := proto.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Metadata.Decimals == nil || *decoded.Metadata.Decimals != 0 || decoded.TotalSupply != token.TotalSupply {
		t.Fatal("presence or raw amount changed")
	}
	missing := proto.Clone(m).(*TokenMetadata)
	missing.Decimals = nil
	if proto.Equal(m, missing) {
		t.Fatal("missing decimals equals explicit zero")
	}
	maximal := &TokenMetadata{Version: 1, Name: strings.Repeat("n", 128), Symbol: strings.Repeat("s", 32), Decimals: proto.Uint32(18), Description: strings.Repeat("d", 1024), IconUri: "https://example.com/" + strings.Repeat("p", 492), IconSha256: make([]byte, 32)}
	if err := ValidateTokenMetadata(maximal); err != nil {
		t.Fatal(err)
	}
	if proto.Size(maximal) > MaxTokenMetadataBytes {
		t.Fatalf("serialized max %d", proto.Size(maximal))
	}
}
