package ratio_setting

import (
	"testing"

	"github.com/stretchr/testify/require"
)

const perImageCfg = `{"seedream":{"mode":"per_image","per_image":{"tiers":[{"max_pixels":2610000,"price":0.13},{"max_pixels":4630000,"price":0.23},{"max_pixels":8300000,"price":0.52}],"input_image":0.05}}}`

func TestPerImageValidateScaleAndPriceForPixels(t *testing.T) {
	loadCfg(t, perImageCfg)
	entry, ok := GetVideoPricing("seedream")
	require.True(t, ok)
	scaled := entry.ScalePrices(2)
	require.InDelta(t, 0.26, scaled.PerImage.Tiers[0].Price, 1e-9)
	require.InDelta(t, 0.1, scaled.PerImage.InputImage, 1e-9)

	tier, hit := entry.PerImage.PriceForPixels(2048 * 2048)
	require.True(t, hit)
	require.Equal(t, 4630000, tier.MaxPixels)
	tier, hit = entry.PerImage.PriceForPixels(99999999)
	require.True(t, hit)
	require.Equal(t, 8300000, tier.MaxPixels, "超过最高档也要按最高档")
}

func TestPerImageValidationRejectsBadConfig(t *testing.T) {
	bad := []string{
		`{"m":{"mode":"per_image","per_image":{"tiers":[],"input_image":0}}}`,
		`{"m":{"mode":"per_image","per_image":{"tiers":[{"max_pixels":2,"price":1},{"max_pixels":2,"price":2}],"input_image":0}}}`,
		`{"m":{"mode":"per_image","per_image":{"tiers":[{"max_pixels":2,"price":0}],"input_image":0}}}`,
		`{"m":{"mode":"per_image","per_image":{"tiers":[{"max_pixels":2,"price":1}],"input_image":-1}}}`,
	}
	for _, tc := range bad {
		require.Error(t, CheckVideoPricingByJSONString(tc), tc)
	}
}
