package common

import (
	"math"
	"testing"
)

func TestMagi2SizeTableMatchesEngine(t *testing.T) {
	want := map[string]map[string]string{
		"540p": {"16:9": "896x512", "9:16": "512x896", "4:3": "832x624", "3:4": "624x832", "1:1": "720x720", "21:9": "1120x480"},
		"720p": {"16:9": "1280x720", "9:16": "720x1280", "4:3": "1120x832", "3:4": "832x1120", "1:1": "960x960", "21:9": "1472x640"},
	}
	for res, ratios := range want {
		for ratio, size := range ratios {
			got, ok := Magi2SizeFor(res, ratio)
			if !ok || got != size {
				t.Fatalf("Magi2SizeFor(%s,%s) = %q,%v; want %q", res, ratio, got, ok, size)
			}
			gotRes, gotRatio, ok := Magi2ResolutionRatioForSize(size)
			if !ok || gotRes != res || gotRatio != ratio {
				t.Fatalf("Magi2ResolutionRatioForSize(%s) = %s,%s,%v; want %s,%s", size, gotRes, gotRatio, ok, res, ratio)
			}
		}
	}
	if _, ok := Magi2SizeFor("1080p", "16:9"); ok {
		t.Fatal("1080p must not be accepted by the self-hosted MAGI-2 size table")
	}
	if _, _, ok := Magi2ResolutionRatioForSize("1920x1080"); ok {
		t.Fatal("1920x1080 must not be accepted by the self-hosted MAGI-2 size table")
	}
}

func TestMagi2RatioAndResolutionNormalization(t *testing.T) {
	if got, ok := NormalizeMagi2Resolution(" 720P "); !ok || got != "720p" {
		t.Fatalf("NormalizeMagi2Resolution(720P) = %q,%v", got, ok)
	}
	if _, ok := NormalizeMagi2Resolution("1080P"); ok {
		t.Fatal("1080P must be rejected")
	}
	if got, ok := NormalizeMagi2Ratio("16:9"); !ok || got != "16:9" {
		t.Fatalf("NormalizeMagi2Ratio(16:9) = %q,%v", got, ok)
	}
	if _, ok := NormalizeMagi2Ratio("adaptive"); ok {
		t.Fatal("adaptive must be rejected")
	}
}

func TestMagi2NearestRatio(t *testing.T) {
	cases := []struct {
		name   string
		aspect float64
		want   string
	}{
		{"landscape", 1280.0 / 720.0, "16:9"},
		{"portrait", 720.0 / 1280.0, "9:16"},
		{"almost square", 1.05, "1:1"},
		{"four three", 1.33, "4:3"},
		{"three four", 0.75, "3:4"},
		{"ultrawide", 2.3, "21:9"},
		{"slightly portrait", 0.58, "9:16"},
	}
	for _, tc := range cases {
		got, ok := Magi2NearestRatio(tc.aspect)
		if !ok || got != tc.want {
			t.Fatalf("Magi2NearestRatio(%v) = %q,%v; want %q", tc.aspect, got, ok, tc.want)
		}
	}
	for _, bad := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		if _, ok := Magi2NearestRatio(bad); ok {
			t.Fatalf("Magi2NearestRatio(%v) should fail", bad)
		}
	}
}

func TestValidateMagi2Duration(t *testing.T) {
	for _, s := range []int{4, 5, 10, 30} {
		if err := ValidateMagi2Duration(s); err != nil {
			t.Fatalf("duration %d: unexpected error %v", s, err)
		}
	}
	for _, s := range []int{0, 3, 31} {
		if err := ValidateMagi2Duration(s); err == nil {
			t.Fatalf("duration %d: expected error", s)
		}
	}
}
