                                                                              
                                                                                                             
package consensus

import (
	"math"
	"math/big"
	"math/bits"
)

const (
	                                                    
	BpsDenom uint64 = 10000
)

var (
	bigZero     = big.NewInt(0)
	bigOne      = big.NewInt(1)
	bigTwo      = big.NewInt(2)
	bigBpsDenom = big.NewInt(int64(BpsDenom))
	                                                                                     
	ContractQtyScale = new(big.Int).Exp(big.NewInt(10), big.NewInt(8), nil)
)

                                                                                                                             
func ParsePositiveBigInt(s string) (*big.Int, bool) {
	v, ok := ParseNonNegBigInt(s)
	if !ok || v.Sign() <= 0 {
		return nil, false
	}
	return v, true
}

                                                                  
func ParseNonNegBigInt(s string) (*big.Int, bool) {
	if len(s) == 0 {
		return nil, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return nil, false
		}
	}
	v, ok := new(big.Int).SetString(s, 10)
	if !ok || v.Sign() < 0 {
		return nil, false
	}
	return v, true
}

                                                                                             
func MulDivHalfUp(a, b, d *big.Int) *big.Int {
	if a == nil || b == nil || d == nil || d.Sign() <= 0 {
		return nil
	}
	prod := new(big.Int).Mul(a, b)
	if prod.Sign() == 0 {
		return new(big.Int)
	}
	half := new(big.Int).Rsh(d, 1)
	if prod.Sign() > 0 {
		prod.Add(prod, half)
		return prod.Quo(prod, d)
	}
	prod.Neg(prod)
	prod.Add(prod, half)
	prod.Quo(prod, d)
	return prod.Neg(prod)
}

                                                                                                                          
func AbsDevBps(a, b *big.Int) uint64 {
	if a == nil || b == nil || a.Sign() <= 0 || b.Sign() <= 0 {
		return math.MaxUint64
	}
	diff := new(big.Int).Sub(a, b)
	diff.Abs(diff)
	diff.Mul(diff, bigBpsDenom)
	diff.Quo(diff, b)
	if !diff.IsUint64() {
		return math.MaxUint64
	}
	return diff.Uint64()
}

                                                                                           
func WithinDevBps(val, ref *big.Int, maxBps uint32) bool {
	if val == nil || ref == nil || val.Sign() <= 0 || ref.Sign() <= 0 {
		return false
	}
	lhs := new(big.Int).Sub(val, ref)
	lhs.Abs(lhs)
	lhs.Mul(lhs, bigBpsDenom)
	rhs := new(big.Int).Mul(ref, big.NewInt(int64(maxBps)))
	return lhs.Cmp(rhs) <= 0
}

                                                                                           
func ExceedsDevBps(val, ref *big.Int, maxBps uint32) bool {
	if val == nil || ref == nil || val.Sign() <= 0 || ref.Sign() <= 0 {
		return true
	}
	return !WithinDevBps(val, ref, maxBps)
}

                                                                                          
func hasStrictTwoThirds(part, total uint64) bool {
	if total == 0 || part == 0 {
		return false
	}
	hi1, lo1 := bits.Mul64(3, part)
	hi2, lo2 := bits.Mul64(2, total)
	return hi1 > hi2 || (hi1 == hi2 && lo1 > lo2)
}

func clampBigInt(x, lo, hi *big.Int) *big.Int {
	if x.Cmp(lo) < 0 {
		return new(big.Int).Set(lo)
	}
	if x.Cmp(hi) > 0 {
		return new(big.Int).Set(hi)
	}
	return new(big.Int).Set(x)
}
