package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestLaunchFrameRoundTripAndValidation(t *testing.T) {
	priv := strings.Repeat("ab", 32)
	wrap := strings.Repeat("cd", 32)

	                                            
	f, err := readPushStdin(strings.NewReader("0x"+strings.ToUpper(priv)+"\n"+wrap+"\n"), false, true, true)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := encodeLaunchFrame(f)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeLaunchFrame(wire)
	if err != nil {
		t.Fatal(err)
	}
	if got.Flags != (flagImportGenesis|flagHasWrapKey) || string(got.Primary) != priv || string(got.WrapKey) != wrap {
		t.Fatalf("unexpected decoded frame: flags=%x priv=%q wrap=%q", got.Flags, got.Primary, got.WrapKey)
	}
	got.wipe()
	if len(got.Primary) != 0 || len(got.WrapKey) != 0 {
		t.Fatal("wipe did not clear slices")
	}

	                      
	payload := `{"btc":"` + priv + `","account":"` + wrap + `"}`
	gf, err := readPushStdin(strings.NewReader(payload+"\n"), true, false, false)
	if err != nil {
		t.Fatal(err)
	}
	gwire, err := encodeLaunchFrame(gf)
	if err != nil {
		t.Fatal(err)
	}
	ggot, err := decodeLaunchFrame(gwire)
	if err != nil || ggot.Flags != flagGuardianKeys || string(ggot.Primary) != payload || len(ggot.WrapKey) != 0 {
		t.Fatalf("guardian frame mismatch: %+v err=%v", ggot, err)
	}
}

func TestLaunchFrameRejectsMalformedInputs(t *testing.T) {
	priv := strings.Repeat("11", 32)
	                       
	for _, tc := range []struct {
		in                      string
		guardian, imp, hasWrap bool
	}{
		{"", false, false, false},
		{"short", false, false, false},
		{priv + "\n" + priv + "\nextra\n", false, false, true},
		{priv + "\n", false, false, true},
		{priv + "\n" + priv + "\n", false, false, false},
		{"{}", true, true, false},
		{"{}", true, false, true},
		{"   \n", true, false, false},
	} {
		if _, err := readPushStdin(strings.NewReader(tc.in), tc.guardian, tc.imp, tc.hasWrap); err == nil {
			t.Fatalf("accepted invalid stdin: %+v", tc)
		}
	}
	                       
	good, _ := encodeLaunchFrame(launchFrame{Flags: 0, Primary: []byte(priv)})
	badMagic := append([]byte(nil), good...)
	badMagic[0] = 'X'
	badVer := append([]byte(nil), good...)
	badVer[4] = 2
	badFlag := append([]byte(nil), good...)
	badFlag[5] = 0x80
	trailing := append(append([]byte(nil), good...), 0x00)
	for _, raw := range [][]byte{nil, good[:5], badMagic, badVer, badFlag, trailing, bytes.Repeat([]byte{'a'}, maxGuardianFrame+1)} {
		if _, err := decodeLaunchFrame(raw); err == nil {
			t.Fatalf("accepted malformed wire frame len=%d", len(raw))
		}
	}
}
