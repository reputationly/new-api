package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestGetVendorsReturnsIndependentCopy(t *testing.T) {
	updatePricingLock.Lock()
	previousPricing := pricingMap
	previousVendors := vendorsList
	previousTime := lastGetPricingTime
	pricingMap = []Pricing{{ModelName: "copy-test"}}
	vendorsList = []PricingVendor{{ID: 1, Name: "original"}}
	lastGetPricingTime = time.Now()
	updatePricingLock.Unlock()
	t.Cleanup(func() {
		updatePricingLock.Lock()
		pricingMap = previousPricing
		vendorsList = previousVendors
		lastGetPricingTime = previousTime
		updatePricingLock.Unlock()
	})

	first := GetVendors()
	require.Len(t, first, 1)
	first[0].Name = "mutated"
	second := GetVendors()
	require.Len(t, second, 1)
	require.Equal(t, "original", second[0].Name, "调用方修改返回切片不得影响定价缓存")
}

func TestGetSupportedEndpointMapReturnsIndependentCopy(t *testing.T) {
	modelSupportEndpointsLock.Lock()
	previous := supportedEndpointMap
	supportedEndpointMap = map[string]common.EndpointInfo{
		"openai": {Path: "/v1/chat/completions", Method: "POST"},
	}
	modelSupportEndpointsLock.Unlock()
	t.Cleanup(func() {
		modelSupportEndpointsLock.Lock()
		supportedEndpointMap = previous
		modelSupportEndpointsLock.Unlock()
	})

	first := GetSupportedEndpointMap()
	require.Equal(t, "/v1/chat/completions", first["openai"].Path)
	first["openai"] = common.EndpointInfo{Path: "/mutated", Method: "GET"}
	second := GetSupportedEndpointMap()
	require.Equal(t, "/v1/chat/completions", second["openai"].Path, "调用方修改返回 map 不得影响全局端点表")
}
