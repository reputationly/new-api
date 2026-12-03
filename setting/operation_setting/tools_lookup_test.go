package operation_setting

import "testing"

func TestLookupToolPriceForModelDistinguishesConfiguredZeroFromMissing(t *testing.T) {
	oldPrices := toolPriceSetting.Prices
	oldCurrencies := toolPriceSetting.Currencies
	t.Cleanup(func() {
		toolPriceSetting.Prices = oldPrices
		toolPriceSetting.Currencies = oldCurrencies
		RebuildToolPriceIndex()
	})

	prices := make(map[string]float64, len(oldPrices)+2)
	for k, v := range oldPrices {
		prices[k] = v
	}
	prices["ark_lookup_test"] = 5
	prices["ark_lookup_test:doubao-*"] = 0
	toolPriceSetting.Prices = prices
	RebuildToolPriceIndex()

	amount, _, found := LookupToolPriceForModel("ark_lookup_test", "doubao-seed")
	if !found || amount != 0 {
		t.Fatalf("prefix zero lookup amount=%v found=%v", amount, found)
	}
	amount, _, found = LookupToolPriceForModel("ark_lookup_test", "other-model")
	if !found || amount != 5 {
		t.Fatalf("default lookup amount=%v found=%v", amount, found)
	}
	if _, _, found = LookupToolPriceForModel("ark_lookup_missing", "doubao-seed"); found {
		t.Fatal("missing key reported found")
	}
}
