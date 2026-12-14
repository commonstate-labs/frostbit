package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dex/pb"
	"dex/stats"
	"google.golang.org/protobuf/proto"
)

func TestHandleHeightQuery_BuildVersionSanitizationAndCompat(t *testing.T) {
	const minerAddr = "0x1111111111111111111111111111111111111111"

	cases := []struct {
		name       string
		setInfo    bool
		inVersion  string
		inCommit   string
		wantVer    string
		wantCommit string
	}{
		{name: "unset_defaults_empty"},
		{name: "valid_semver_and_uppercase_commit", setInfo: true, inVersion: " v1.2.3-rc.1+build.4 ", inCommit: " ABCDEF0123 ", wantVer: "v1.2.3-rc.1+build.4", wantCommit: "abcdef0123"},
		{name: "dev_with_unknown_commit", setInfo: true, inVersion: "dev", inCommit: "unknown", wantVer: "dev", wantCommit: ""},
		{name: "invalid_commit_keeps_valid_version", setInfo: true, inVersion: "v0.9.0", inCommit: "not-hex!", wantVer: "v0.9.0", wantCommit: ""},
		{name: "short_commit_rejected", setInfo: true, inVersion: "v0.9.0", inCommit: "abc123", wantVer: "v0.9.0", wantCommit: ""},
		{name: "oversized_version_rejected", setInfo: true, inVersion: strings.Repeat("a", 65), inCommit: "abcdef0", wantVer: "", wantCommit: "abcdef0"},
		{name: "malformed_chars_rejected", setInfo: true, inVersion: "v1.0.0<script>", inCommit: "abcdef0123456789", wantVer: "", wantCommit: "abcdef0123456789"},
		{name: "leading_symbol_rejected", setInfo: true, inVersion: ".1.0.0", inCommit: "abcdef0", wantVer: "", wantCommit: "abcdef0"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hm := &HandlerManager{address: minerAddr, Stats: stats.NewStats()}
			if tc.setInfo {
				hm.SetBuildInfo(tc.inVersion, tc.inCommit)
			}
			rr := httptest.NewRecorder()
			hm.HandleHeightQuery(rr, httptest.NewRequest(http.MethodGet, "/heightquery", nil))
			if rr.Code != http.StatusOK {
				t.Fatalf("status=%d, want 200", rr.Code)
			}
			var got pb.HeightResponse
			if err := pb.UnmarshalSanitize(rr.Body.Bytes(), &got); err != nil {
				t.Fatalf("UnmarshalSanitize failed: %v", err)
			}
			if got.Address != minerAddr || got.DexVersion != tc.wantVer || got.BuildCommit != tc.wantCommit {
				t.Fatalf("got=(addr=%q ver=%q commit=%q), want=(%q %q %q)",
					got.Address, got.DexVersion, got.BuildCommit, minerAddr, tc.wantVer, tc.wantCommit)
			}
		})
	}

	                                                                                   
	legacyWire, err := proto.Marshal(&pb.HeightResponse{LastAcceptedHeight: 42, CurrentHeight: 43, Address: minerAddr})
	if err != nil {
		t.Fatalf("marshal legacy: %v", err)
	}
	var legacy pb.HeightResponse
	if err := pb.UnmarshalSanitize(legacyWire, &legacy); err != nil {
		t.Fatalf("unmarshal legacy: %v", err)
	}
	if legacy.LastAcceptedHeight != 42 || legacy.DexVersion != "" || legacy.BuildCommit != "" {
		t.Fatalf("unexpected legacy decode: %+v", &legacy)
	}
}
