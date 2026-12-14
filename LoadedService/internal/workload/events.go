package workload

import (
	"encoding/json"
	"math/rand"
	"net/http"
	"strconv"
)

type EventsResponse struct {
	ClientID int64   `json:"clientID"`
	Values   []int64 `json:"values"`
}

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

func (s *EventSource) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		clientID, err := strconv.ParseInt(r.URL.Query().Get("clientID"), 10, 64)
		if err != nil || clientID < 0 {
			http.Error(w, "clientID must be a non-negative integer", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(EventsResponse{ClientID: clientID, Values: s.Events(clientID)})
	})
	return mux
}
