package common

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
)

// Boss 看板里火山账户的 SecretAccessKey 只加密落库，页面和日志永远拿不到明文。
// 与 ARK_ASSET_ENCRYPT_KEY 分开，避免素材库的密钥轮换/丢失顺带把火山凭证弄坏。
var (
	bossVolcanoEncryptKey []byte
	bossVolcanoKeyOnce    sync.Once
)

func bossVolcanoKey() []byte {
	bossVolcanoKeyOnce.Do(func() {
		encHex := os.Getenv("BOSS_DASHBOARD_ENCRYPT_KEY")
		if len(encHex) == 64 {
			if key, err := hex.DecodeString(encHex); err == nil {
				bossVolcanoEncryptKey = key
			}
		}
		if bossVolcanoEncryptKey == nil {
			// 与素材库凭证相同的兜底：没有独立 key 时从全局 CryptoSecret 派生。
			// 这样只升级本功能不会要求运维先发明一个新的必填环境变量；但
			// CryptoSecret 随机重启会导致旧密文无法解密，生产仍应单独设置。
			sum := sha256.Sum256([]byte("boss-dashboard-volcano-secret:" + CryptoSecret))
			bossVolcanoEncryptKey = sum[:]
		}
	})
	return bossVolcanoEncryptKey
}

const BossVolcanoCipherPrefix = "bossvolcenc:"

func EncryptBossVolcanoSecret(plain string) (string, error) {
	block, err := aes.NewCipher(bossVolcanoKey())
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nil, nonce, []byte(plain), nil)
	combined := append(nonce, ciphertext...)
	return BossVolcanoCipherPrefix + base64.StdEncoding.EncodeToString(combined), nil
}

func IsBossVolcanoCipher(v string) bool {
	return strings.HasPrefix(v, BossVolcanoCipherPrefix)
}

func DecryptBossVolcanoSecret(enc string) (string, error) {
	enc = strings.TrimPrefix(enc, BossVolcanoCipherPrefix)
	combined, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(bossVolcanoKey())
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonceSize := gcm.NonceSize()
	if len(combined) < nonceSize {
		return "", errors.New("boss volcano: ciphertext too short")
	}
	nonce, ciphertext := combined[:nonceSize], combined[nonceSize:]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}
