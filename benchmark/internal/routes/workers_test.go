package routes

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/itmo-vkr/dwss/clientroute"
)

func TestDistributeRatePreservesTotal(t *testing.T) {
	got := distributeRate(4, 50)
	want := []int{13, 13, 12, 12}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("distributeRate(4, 50) = %v, want %v", got, want)
	}
	total := 0
	for _, rate := range got {
		total += rate
	}
	if total != 50 {
		t.Fatalf("total rate = %d, want 50", total)
	}
}

func TestRecorderTimelineSeparatesStartsAndCompletions(t *testing.T) {
	start := time.Now()
	rec := NewRecorder()
	rec.Add(start, 100*time.Millisecond, 100, http.StatusOK, nil)
	rec.Add(start.Add(1500*time.Millisecond), 200*time.Millisecond, 0, http.StatusInternalServerError, nil)
	rec.Add(start.Add(2*time.Second), 100*time.Millisecond, 0, 0, context.DeadlineExceeded)

	timeline := rec.Timeline(start)
	if len(timeline) != 3 {
		t.Fatalf("timeline length = %d, want 3", len(timeline))
	}
	if timeline[0].Started != 1 || timeline[0].Completed != 1 || timeline[0].OK != 1 {
		t.Fatalf("first bucket = %+v", timeline[0])
	}
	if timeline[1].Started != 1 || timeline[1].Completed != 1 || timeline[1].Failed != 1 {
		t.Fatalf("second bucket = %+v", timeline[1])
	}
	if timeline[2].Started != 1 || timeline[2].Failed != 1 || timeline[2].P99Ns <= 0 {
		t.Fatalf("third bucket = %+v", timeline[2])
	}

	ok, failed := rec.Window(start.Add(time.Second), start.Add(2*time.Second))
	if ok != 0 || failed != 1 {
		t.Fatalf("window ok/failed = %d/%d, want 0/1", ok, failed)
	}
	breakdown := rec.ErrorBreakdown()
	if breakdown["http_5xx"] != 1 || breakdown["timeout"] != 1 {
		t.Fatalf("error breakdown = %v", breakdown)
	}
	if examples := rec.ErrorExamples(); examples["timeout"] != context.DeadlineExceeded.Error() {
		t.Fatalf("error examples = %v", examples)
	}

	phase := rec.Phase("test", start, start.Add(time.Second), start)
	if phase.RequestsStarted != 1 || phase.RequestsOK != 1 || phase.ErrorShare != 0 {
		t.Fatalf("phase = %+v", phase)
	}
	if drained := rec.DrainCompleted(start.Add(1600 * time.Millisecond)); drained != 1 {
		t.Fatalf("drain completed = %d, want 1", drained)
	}
}

func TestErrorClass(t *testing.T) {
	tests := []struct {
		status int
		err    error
		want   string
	}{
		{http.StatusOK, nil, "ok"},
		{http.StatusInternalServerError, nil, "http_5xx"},
		{http.StatusBadRequest, nil, "http_4xx"},
		{0, clientroute.ErrNoActiveInstance, "no_active"},
		{0, context.DeadlineExceeded, "timeout"},
		{0, context.Canceled, "canceled"},
		{0, errors.New("connection refused"), "transport"},
	}
	for _, tt := range tests {
		if got := ErrorClass(tt.status, tt.err); got != tt.want {
			t.Errorf("ErrorClass(%d, %v) = %q, want %q", tt.status, tt.err, got, tt.want)
		}
	}
}
