package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

const (
	                                                                               
	PQAddressHRP = "pq"
	                                                                                     
	PQAddressVersionMLDSA65 byte = 0
	                                                                                           
	PQAddressVersionSLHDSA byte = 1
	                                                                                                                                 
	PQAddressLength = 62

	                                                                                           
	SessionAddressPrefix = "session:"
	                                                             
	SessionAddressLength = 40

	pqAddrDomain  = "FrostBit:PQAddr\x00"
	bech32mConst  = uint32(0x2bc830a3)
	bech32Charset = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"
)

var bech32Rev = func() [128]int8 {
	var t [128]int8
	for i := range t {
		t[i] = -1
	}
	for i := 0; i < len(bech32Charset); i++ {
		t[bech32Charset[i]] = int8(i)
	}
	return t
}()

var bech32Gen = [5]uint32{0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3}

func bech32Polymod(values []byte) uint32 {
	chk := uint32(1)
	for _, v := range values {
		b := chk >> 25
		chk = ((chk & 0x1ffffff) << 5) ^ uint32(v)
		for i := 0; i < 5; i++ {
			if (b>>uint(i))&1 != 0 {
				chk ^= bech32Gen[i]
			}
		}
	}
	return chk
}

func bech32HRPExpand(hrp string) []byte {
	ret := make([]byte, len(hrp)*2+1)
	for i := 0; i < len(hrp); i++ {
		ret[i] = hrp[i] >> 5
		ret[len(hrp)+1+i] = hrp[i] & 31
	}
	return ret
}

func convertBits(data []byte, fromBits, toBits uint, pad bool) ([]byte, bool) {
	var acc uint32
	var bits uint
	maxv := uint32((1 << toBits) - 1)
	out := make([]byte, 0, (len(data)*int(fromBits)+int(toBits)-1)/int(toBits))
	for _, val := range data {
		if uint32(val)>>fromBits != 0 {
			return nil, false
		}
		acc = (acc << fromBits) | uint32(val)
		bits += fromBits
		for bits >= toBits {
			bits -= toBits
			out = append(out, byte((acc>>bits)&maxv))
		}
	}
	if pad {
		if bits > 0 {
			out = append(out, byte((acc<<(toBits-bits))&maxv))
		}
	} else if bits >= fromBits || ((acc<<(toBits-bits))&maxv) != 0 {
		return nil, false
	}
	return out, true
}

                                                                          
func ComputePQAddressDigest(version byte, rawPubKey []byte) [32]byte {
	h := sha256.New()
	h.Write([]byte(pqAddrDomain))
	h.Write([]byte{version})
	h.Write(rawPubKey)
	var out [32]byte
	h.Sum(out[:0])
	return out
}

                                                                                          
func EncodePQAddress(version byte, digest32 [32]byte) (string, bool) {
	if version > 31 {
		return "", false
	}
	five, ok := convertBits(digest32[:], 8, 5, true)
	if !ok || len(five) != 52 {
		return "", false
	}
	data := make([]byte, 0, 53)
	data = append(data, version)
	data = append(data, five...)

	values := append(bech32HRPExpand(PQAddressHRP), data...)
	values = append(values, 0, 0, 0, 0, 0, 0)
	mod := bech32Polymod(values) ^ bech32mConst

	var sb strings.Builder
	sb.Grow(PQAddressLength)
	sb.WriteString(PQAddressHRP)
	sb.WriteByte('1')
	for _, d := range data {
		sb.WriteByte(bech32Charset[d])
	}
	for i := 0; i < 6; i++ {
		sb.WriteByte(bech32Charset[(mod>>uint(5*(5-i)))&31])
	}
	return sb.String(), true
}

                                                                                 
func DerivePQAddress(version byte, rawPubKey []byte) (string, bool) {
	if len(rawPubKey) == 0 || version > 31 {
		return "", false
	}
	return EncodePQAddress(version, ComputePQAddressDigest(version, rawPubKey))
}

                                                                                                                                 
func DecodePQAddress(address string) (byte, [32]byte, bool) {
	var zero [32]byte
	if len(address) != PQAddressLength || address[0] != 'p' || address[1] != 'q' || address[2] != '1' {
		return 0, zero, false
	}
	raw := make([]byte, PQAddressLength-3)
	for i := 3; i < PQAddressLength; i++ {
		c := address[i]
		if c >= 128 {
			return 0, zero, false
		}
		v := bech32Rev[c]
		if v < 0 {
			return 0, zero, false
		}
		raw[i-3] = byte(v)
	}
	values := append(bech32HRPExpand(PQAddressHRP), raw...)
	if bech32Polymod(values) != bech32mConst {
		return 0, zero, false
	}
	data := raw[:len(raw)-6]                            
	if len(data) != 53 {
		return 0, zero, false
	}
	version := data[0]
	eight, ok := convertBits(data[1:], 5, 8, false)
	if !ok || len(eight) != 32 {
		return 0, zero, false
	}
	var digest [32]byte
	copy(digest[:], eight)
	return version, digest, true
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

                                                                                             
func IsCanonicalEVMAddress(address string) bool {
	return len(address) == 42 && address[0] == '0' && address[1] == 'x' && isLowerHex(address[2:])
}

                                                                                                                   
func IsCanonicalPQAddress(address string) bool {
	version, _, ok := DecodePQAddress(address)
	return ok && version == PQAddressVersionMLDSA65
}

                                                                                                          
func IsSessionAddress(address string) bool {
	return len(address) == SessionAddressLength && strings.HasPrefix(address, SessionAddressPrefix) && isLowerHex(address[len(SessionAddressPrefix):])
}

                                                                                                                           
func IsCanonicalUserAddress(address string, v11Active bool) bool {
	if IsCanonicalEVMAddress(address) {
		return true
	}
	return v11Active && IsCanonicalPQAddress(address)
}

                                                                               
                                                                                    
                                                           
func IsCanonicalAccountAddress(address string) bool {
	return IsCanonicalEVMAddress(address) || IsCanonicalPQAddress(address)
}

                                                                                   
                                                                                          
func DecodeCanonicalAccountKey(address string) (byte, []byte, bool) {
	if IsCanonicalEVMAddress(address) {
		b, err := hex.DecodeString(address[2:])
		if err != nil || len(b) != 20 {
			return 0, nil, false
		}
		return 0, b, true
	}
	if ver, digest, ok := DecodePQAddress(address); ok && ver == PQAddressVersionMLDSA65 {
		out := make([]byte, 33)
		out[0] = ver
		copy(out[1:], digest[:])
		return 1, out, true
	}
	return 0, nil, false
}
