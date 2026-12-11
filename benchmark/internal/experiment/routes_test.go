package experiment

import (
	"math"
	"testing"

	"github.com/itmo-vkr/dwss/benchmark/internal/profile"
	"github.com/itmo-vkr/dwss/benchmark/internal/routes"
	"github.com/itmo-vkr/dwss/clientroute"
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

func TestCollectShadowMetrics(t *testing.T) {
	attacks := []*routes.Attack{
		{ShadowMetrics: func() clientroute.ShadowMetrics {
			return clientroute.ShadowMetrics{Sent: 10, Errors: 1, Dropped: 2}
		}},
		{ShadowMetrics: func() clientroute.ShadowMetrics {
			return clientroute.ShadowMetrics{Sent: 5}
		}},
		{},
	}
	var res RouteResult
	collectShadowMetrics(attacks, &res)
	if res.ShadowSent != 15 || res.ShadowErrors != 1 || res.ShadowDropped != 2 {
		t.Fatalf("shadow metrics = %+v", res)
	}
	if len(res.Warnings) != 2 {
		t.Fatalf("warnings = %v", res.Warnings)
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
