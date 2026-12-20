package common

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBossVolcanoSecretRoundTrip(t *testing.T) {
	plain := "sk-volcano-secret-123"
	first, err := EncryptBossVolcanoSecret(plain)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(first, BossVolcanoCipherPrefix))
	require.NotContains(t, first, plain)

	second, err := EncryptBossVolcanoSecret(plain)
	require.NoError(t, err)
	require.NotEqual(t, first, second, "每次加密应使用独立 nonce")

	for _, encrypted := range []string{first, second} {
		got, err := DecryptBossVolcanoSecret(encrypted)
		require.NoError(t, err)
		require.Equal(t, plain, got)
	}
}

func TestBossVolcanoSecretRejectsModifiedCiphertext(t *testing.T) {
	encrypted, err := EncryptBossVolcanoSecret("secret")
	require.NoError(t, err)
	modified := encrypted[:len(encrypted)-1] + "A"
	if strings.HasSuffix(encrypted, "A") {
		modified = encrypted[:len(encrypted)-1] + "B"
	}
	_, err = DecryptBossVolcanoSecret(modified)
	require.Error(t, err)
}
