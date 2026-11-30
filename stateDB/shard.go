                   
package statedb

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

                         

var (
	shardNames1 = [16]string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "a", "b", "c", "d", "e", "f"}
	shardNames2 = func() [256]string {
		var out [256]string
		for i := range out {
			out[i] = fmt.Sprintf("%02x", i)
		}
		return out
	}()
)

func shardCountForWidth(width int) int {
	if width == 2 {
		return 256
	}
	return 16
}

func shardNameForIndex(idx, width int) string {
	if width == 2 {
		return shardNames2[idx]
	}
	return shardNames1[idx]
}

func shardIndexOf(addr string, width int) int {
	sum := sha256.Sum256([]byte(addr))
	if width == 2 {
		return int(sum[0])
	}
	return int(sum[0] >> 4)
}

func shardOf(addr string, width int) string {
	if width == 1 || width == 2 {
		return shardNameForIndex(shardIndexOf(addr, width), width)
	}
	sum := sha256.Sum256([]byte(addr))
	return hex.EncodeToString(sum[:])[:width]
}
