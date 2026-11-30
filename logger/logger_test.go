package logger

import (
	"testing"

	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

func TestQuotaFormattingNormalizesRoundedNegativeZero(t *testing.T) {
	settings := operation_setting.GetGeneralSetting()
	previousSettings := *settings
	previousRate := billing_setting.ModelSourceRate2JSONString()
	t.Cleanup(func() {
		*settings = previousSettings
		if err := billing_setting.UpdateModelSourceRateByJSONString(previousRate); err != nil {
			t.Error(err)
		}
	})
	settings.CustomCurrencySymbol = "¤"
	settings.CustomCurrencyExchangeRate = 0.5

	tests := []struct {
		name, mode, rate string
		quota            int
		full, short      string
	}{
		{"cny rounds to zero at two digits only", "CNY", "2", -1, "¥-0.000000001", "¥0.00"},
		{"zero", "CNY", "2", 0, "¥0.000000000", "¥0.00"},
		{"visible negative", "CNY", "2", -6000000, "¥-0.006000000", "¥-0.01"},
		{"visible positive", "CNY", "2", 6000000, "¥0.006000000", "¥0.01"},
		{"usd rounds to zero", "USD", "2", -1, "＄0.000000", "＄0.00"},
		{"custom rounds to zero", "CUSTOM", "2", -1, "¤0.000000000", "¤0.00"},
		{"missing rate falls back to cny", "USD", "", -1, "¥0.000000", "¥0.00"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			settings.QuotaDisplayType = test.mode
			if err := billing_setting.UpdateModelSourceRateByJSONString(test.rate); err != nil {
				t.Fatal(err)
			}
			for _, format := range []struct {
				name string
				run  func(int) string
				want string
			}{
				{"FormatQuota", FormatQuota, test.full},
				{"FormatQuotaShort", FormatQuotaShort, test.short},
				{"LogQuota", LogQuota, test.full + " 额度"},
				{"LogQuotaShort", LogQuotaShort, test.short + " 额度"},
			} {
				if got := format.run(test.quota); got != format.want {
					t.Errorf("%s(%d) = %q, want %q", format.name, test.quota, got, format.want)
				}
			}
		})
	}
}
