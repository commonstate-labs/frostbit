package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	frameMagic          = "DXFD"
	frameVersion   byte = 1
	headerBytes         = 4 + 1 + 1 + 2 + 2                                                          
	maxNodeFrame        = 256
	maxGuardianFrame    = 65536
	ackOK          byte = 0x06
	ackErr         byte = 0x15

	flagImportGenesis byte = 1 << 0
	flagHasWrapKey    byte = 1 << 1
	flagGuardianKeys  byte = 1 << 2
	knownFlagsMask    byte = flagImportGenesis | flagHasWrapKey | flagGuardianKeys
)

type launchFrame struct {
	Flags   byte
	Primary []byte                                                                      
	WrapKey []byte                                   
}

func (f *launchFrame) wipe() {
	clear(f.Primary)
	clear(f.WrapKey)
	f.Primary = nil
	f.WrapKey = nil
}

func normalizeHexSecret32(raw []byte) ([]byte, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) >= 2 && trimmed[0] == '0' && (trimmed[1] == 'x' || trimmed[1] == 'X') {
		trimmed = trimmed[2:]
	}
	if len(trimmed) != 64 {
		return nil, fmt.Errorf("expected 32-byte hex secret (64 hex chars), got %d", len(trimmed))
	}
	var decoded [32]byte
	if _, err := hex.Decode(decoded[:], trimmed); err != nil {
		clear(decoded[:])
		return nil, fmt.Errorf("invalid hex secret: %w", err)
	}
	out := make([]byte, 64)
	hex.Encode(out, decoded[:])
	clear(decoded[:])
	return out, nil
}

func validateFrameFields(f launchFrame) error {
	if f.Flags&^knownFlagsMask != 0 {
		return fmt.Errorf("unknown frame flags: 0x%02x", f.Flags)
	}
	if f.Flags&flagGuardianKeys != 0 {
		if f.Flags&(flagImportGenesis|flagHasWrapKey) != 0 || len(f.WrapKey) != 0 {
			return errors.New("guardian mode cannot set node flags or wrap key")
		}
		if len(f.Primary) == 0 || len(f.Primary) > maxGuardianFrame-headerBytes {
			return errors.New("guardian key payload length out of range")
		}
		return nil
	}
	if _, err := normalizeHexSecret32(f.Primary); err != nil {
		return fmt.Errorf("primary private key: %w", err)
	}
	hasWrap := f.Flags&flagHasWrapKey != 0
	if hasWrap {
		if _, err := normalizeHexSecret32(f.WrapKey); err != nil {
			return fmt.Errorf("wrap key: %w", err)
		}
	} else if len(f.WrapKey) != 0 {
		return errors.New("unexpected wrap key without wrap-key flag")
	}
	if headerBytes+len(f.Primary)+len(f.WrapKey) > maxNodeFrame {
		return errors.New("node launch frame exceeds size budget")
	}
	return nil
}

func encodeLaunchFrame(f launchFrame) ([]byte, error) {
	if err := validateFrameFields(f); err != nil {
		return nil, err
	}
	buf := make([]byte, headerBytes+len(f.Primary)+len(f.WrapKey))
	copy(buf[0:4], frameMagic)
	buf[4] = frameVersion
	buf[5] = f.Flags
	binary.BigEndian.PutUint16(buf[6:8], uint16(len(f.Primary)))
	binary.BigEndian.PutUint16(buf[8:10], uint16(len(f.WrapKey)))
	copy(buf[10:10+len(f.Primary)], f.Primary)
	copy(buf[10+len(f.Primary):], f.WrapKey)
	return buf, nil
}

func decodeLaunchFrame(raw []byte) (launchFrame, error) {
	if len(raw) < headerBytes || len(raw) > maxGuardianFrame {
		return launchFrame{}, errors.New("launch frame size out of bounds")
	}
	if string(raw[0:4]) != frameMagic || raw[4] != frameVersion {
		return launchFrame{}, errors.New("invalid launch frame header or version")
	}
	flags := raw[5]
	pLen := int(binary.BigEndian.Uint16(raw[6:8]))
	wLen := int(binary.BigEndian.Uint16(raw[8:10]))
	if headerBytes+pLen+wLen != len(raw) {
		return launchFrame{}, errors.New("launch frame length mismatch")
	}
	f := launchFrame{
		Flags:   flags,
		Primary: append([]byte(nil), raw[10:10+pLen]...),
		WrapKey: append([]byte(nil), raw[10+pLen:]...),
	}
	if err := validateFrameFields(f); err != nil {
		f.wipe()
		return launchFrame{}, err
	}
	return f, nil
}

func readPushStdin(r io.Reader, guardianMode, importGenesis, hasWrapKey bool) (launchFrame, error) {
	limit := int64(maxNodeFrame)
	if guardianMode {
		if importGenesis || hasWrapKey {
			return launchFrame{}, errors.New("guardian mode cannot use --import-genesis or --has-wrap-key")
		}
		limit = maxGuardianFrame - headerBytes
	}
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	defer clear(raw)
	if err != nil {
		return launchFrame{}, err
	}
	if int64(len(raw)) > limit {
		return launchFrame{}, errors.New("stdin secret payload exceeds size limit")
	}
	if guardianMode {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 {
			return launchFrame{}, errors.New("empty guardian key payload on stdin")
		}
		return launchFrame{Flags: flagGuardianKeys, Primary: append([]byte(nil), trimmed...)}, nil
	}
	lines := strings.Split(strings.ReplaceAll(strings.TrimRight(string(raw), "\r\n"), "\r\n", "\n"), "\n")
	wantLines := 1
	if hasWrapKey {
		wantLines = 2
	}
	if len(lines) != wantLines {
		return launchFrame{}, fmt.Errorf("expected %d secret line(s) on stdin, got %d", wantLines, len(lines))
	}
	priv, err := normalizeHexSecret32([]byte(lines[0]))
	if err != nil {
		return launchFrame{}, fmt.Errorf("private key: %w", err)
	}
	var flags byte
	if importGenesis {
		flags |= flagImportGenesis
	}
	var wrap []byte
	if hasWrapKey {
		flags |= flagHasWrapKey
		wrap, err = normalizeHexSecret32([]byte(lines[1]))
		if err != nil {
			clear(priv)
			return launchFrame{}, fmt.Errorf("wrap key: %w", err)
		}
	}
	return launchFrame{Flags: flags, Primary: priv, WrapKey: wrap}, nil
}
