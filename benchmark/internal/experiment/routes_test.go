package experiment

import (
	"math"
	"testing"

	"github.com/itmo-vkr/dwss/benchmark/internal/profile"
)

func TestExpectedShadowsUsesMeasurementWindow(t *testing.T) {
	m := profile.Manifest{
		RPS: 400, RampSteps: "0,0.05,0.15,0.35,0.60,1.0",
		RampIntervalSec: 10, RampMode: "steps",
	}
	got := expectedShadows(m, 60, 20)
	want := 16200.0
	if math.Abs(got-want) > 0.001 {
		t.Fatalf("expectedShadows = %.0f, want %.0f", got, want)
	}
}

func TestExpectedShadowsFixedModeIncludesHoldAtFullRatio(t *testing.T) {
	m := profile.Manifest{
		RPS: 400, RampSteps: "0,0.05,0.15,0.35,0.60,1.0",
		RampIntervalSec: 10, RampMode: "fixed", RampFixed: 0.3,
	}
	got := expectedShadows(m, 60, 10)
	want := 21200.0
	if math.Abs(got-want) > 0.001 {
		t.Fatalf("expectedShadows = %.0f, want %.0f", got, want)
	}
}
