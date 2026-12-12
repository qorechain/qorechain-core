package types

import (
	"fmt"
	"math/big"
)

// Base58EncodeBytes encodes any byte string in the Bitcoin alphabet, as
// Solana encodes signatures (64 bytes) and wire transactions.
func Base58EncodeBytes(b []byte) string {
	leadingZeros := 0
	for _, c := range b {
		if c != 0 {
			break
		}
		leadingZeros++
	}
	n := new(big.Int).SetBytes(b)
	base := big.NewInt(58)
	mod := new(big.Int)
	var out []byte
	for n.Sign() > 0 {
		n.DivMod(n, base, mod)
		out = append(out, base58Alphabet[mod.Int64()])
	}
	for i := 0; i < leadingZeros; i++ {
		out = append(out, base58Alphabet[0])
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return string(out)
}

// Base58DecodeBytes decodes a Base58 string of at most maxLen decoded bytes.
// The length bound is checked on the string first (each character carries
// less than 6 bits), so an attacker-sized input never reaches the big-number
// arithmetic.
func Base58DecodeBytes(s string, maxLen int) ([]byte, error) {
	if len(s) == 0 {
		return nil, fmt.Errorf("empty base58 string")
	}
	// ceil(maxLen * 8 / log2(58)) < maxLen*138/100 + 2
	if len(s) > maxLen*138/100+2 {
		return nil, fmt.Errorf("base58 string longer than %d bytes", maxLen)
	}
	n := new(big.Int)
	base := big.NewInt(58)
	leadingOnes := 0
	counting := true
	for i := 0; i < len(s); i++ {
		v := base58LookupTable[s[i]]
		if v < 0 {
			return nil, fmt.Errorf("invalid Base58 character: %c", s[i])
		}
		if counting && s[i] == base58Alphabet[0] {
			leadingOnes++
		} else {
			counting = false
		}
		n.Mul(n, base)
		n.Add(n, big.NewInt(int64(v)))
	}
	body := n.Bytes()
	if leadingOnes+len(body) > maxLen {
		return nil, fmt.Errorf("base58 string longer than %d bytes", maxLen)
	}
	out := make([]byte, leadingOnes+len(body))
	copy(out[leadingOnes:], body)
	return out, nil
}
