package arkassetlib

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"math/big"
)

// GenerateAccessKeyPair AK = "AKNA" + 20 位大写字母数字；SK = 40 位 base62。均 crypto/rand。
func GenerateAccessKeyPair() (ak, sk string, err error) {
	akPart, err := randomFromAlphabet("ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789", 20)
	if err != nil {
		return "", "", err
	}
	skPart, err := randomFromAlphabet("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789", 40)
	if err != nil {
		return "", "", err
	}
	return "AKNA" + akPart, skPart, nil
}

func randomFromAlphabet(alphabet string, n int) (string, error) {
	out := make([]byte, n)
	max := big.NewInt(int64(len(alphabet)))
	for i := range out {
		x, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = alphabet[x.Int64()]
	}
	return string(out), nil
}

// LivenessDigest 与 actions.go 内部同一个摘要（真人认证会话归属校验）。
func LivenessDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
