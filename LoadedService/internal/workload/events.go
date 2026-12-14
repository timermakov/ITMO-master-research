package workload

import "math/rand"

type EventSource struct {
	seed            int64
	eventsPerClient int
}

func NewEventSource(seed int64, eventsPerClient int) *EventSource {
	return &EventSource{seed: seed, eventsPerClient: eventsPerClient}
}

func (s *EventSource) Events(clientID int64) []int64 {
	r := rand.New(rand.NewSource(s.seed ^ (clientID * 0x5deece66d)))
	values := make([]int64, s.eventsPerClient)
	for i := range values {
		values[i] = r.Int63n(1_000_000)
	}
	return values
}
