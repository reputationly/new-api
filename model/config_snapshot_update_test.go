package model

import (
	"fmt"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

func TestLayeredConfigGetterSnapshotConcurrentWithOptionUpdate(t *testing.T) {
	withOptionMap(t)
	original := operation_setting.GetGeneralSetting().DocsLink
	t.Cleanup(func() {
		_ = updateOptionMap("general_setting.docs_link", original)
	})

	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					_ = operation_setting.GetGeneralSetting().DocsLink
					_ = operation_setting.GetQuotaDisplayType()
				}
			}
		}()
	}
	for i := 0; i < 50; i++ {
		require.NoError(t, updateOptionMap("general_setting.docs_link", fmt.Sprintf("https://docs-%d.example.com", i)))
	}
	close(stop)
	wg.Wait()
	require.Equal(t, "https://docs-49.example.com", operation_setting.GetGeneralSetting().DocsLink)
}
