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

// 素材库用户 AK/SK 与真人认证 token 的落库加密。与 obs_crypto.go 同款 AES-256-GCM，
// 独立密钥 ARK_ASSET_ENCRYPT_KEY（hex-64 = 32 字节）。
//
// 与 OBS 的关键差别：**不允许随机密钥回落**。OBS 随机密钥的代价是重启后管理员要
// 重填一次系统设置；素材库的 SK 是发给用户的凭证，随机密钥意味着重启后所有用户的
// 签名全部失效、且无法恢复。所以没配密钥时回落到 sha256("ark-asset-secret:"+CryptoSecret)
// ——CryptoSecret 由 CRYPTO_SECRET / SESSION_SECRET 固定下来才是可用的部署，
// 启动日志会对这种情形给出警告。
var (
	arkAssetEncryptKey []byte
	arkAssetKeyOnce    sync.Once
)

func arkAssetKey() []byte {
	arkAssetKeyOnce.Do(func() {
		encHex := os.Getenv("ARK_ASSET_ENCRYPT_KEY")
		if len(encHex) == 64 {
			if key, err := hex.DecodeString(encHex); err == nil {
				arkAssetEncryptKey = key
			}
		}
		if arkAssetEncryptKey == nil {
			if encHex != "" {
				SysLog("WARNING: ARK_ASSET_ENCRYPT_KEY 已设置但不是 64 个十六进制字符（32 字节），本次回落到 CRYPTO_SECRET 派生密钥。")
			}
			sum := sha256.Sum256([]byte("ark-asset-secret:" + CryptoSecret))
			arkAssetEncryptKey = sum[:]
			if os.Getenv("CRYPTO_SECRET") == "" && os.Getenv("SESSION_SECRET") == "" {
				SysLog("WARNING: ARK_ASSET_ENCRYPT_KEY 未设置且 CRYPTO_SECRET/SESSION_SECRET 均为随机值，" +
					"重启后素材库用户 SK 与真人认证 token 将无法解密。生成方式：openssl rand -hex 32")
			}
		}
	})
	return arkAssetEncryptKey
}

// ArkAssetCipherPrefix 密文标记前缀。
const ArkAssetCipherPrefix = "arkenc:"

// EncryptArkAssetSecret 用 AES-256-GCM 加密素材库凭证明文。
// 输出为 arkenc: 前缀 + base64(nonce || ciphertext)。
func EncryptArkAssetSecret(plain string) (string, error) {
	block, err := aes.NewCipher(arkAssetKey())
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
	return ArkAssetCipherPrefix + base64.StdEncoding.EncodeToString(combined), nil
}

// IsArkAssetCipher 判断存储值是否带密文标记。
func IsArkAssetCipher(v string) bool {
	return strings.HasPrefix(v, ArkAssetCipherPrefix)
}

// DecryptArkAssetSecret 解密 [arkenc:]base64(nonce || ciphertext) 密文。
func DecryptArkAssetSecret(enc string) (string, error) {
	enc = strings.TrimPrefix(enc, ArkAssetCipherPrefix)
	combined, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(arkAssetKey())
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonceSize := gcm.NonceSize()
	if len(combined) < nonceSize {
		return "", errors.New("ark asset: ciphertext too short")
	}
	nonce, ciphertext := combined[:nonceSize], combined[nonceSize:]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}
