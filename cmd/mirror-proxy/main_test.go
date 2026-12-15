package main

import (
	"testing"

	"github.com/itmo-vkr/dwss/warmkit"
)

func TestActiveAddressDistributesAcrossConfiguredInstances(t *testing.T) {
	router := &proxyRouter{}
	cfg := warmkit.MirrorConfig{ActiveInstanceIDs: []string{"active-1", "active-2", "active-3"}}
	instances := map[string]string{"active-1": "active:8080", "active-2": "active-2:8080", "active-3": ""}
	want := []string{"active:8080", "active-2:8080", "active:8080", "active-2:8080"}
	for i, expected := range want {
		got, ok := router.activeAddress(cfg, instances)
		if !ok || got != expected {
			t.Fatalf("request %d address = %q, %t, want %q", i, got, ok, expected)
		}
	}
}

func TestActiveAddressSupportsLegacySingleInstance(t *testing.T) {
	router := &proxyRouter{}
	cfg := warmkit.MirrorConfig{ActiveInstanceID: "active-1"}
	got, ok := router.activeAddress(cfg, map[string]string{"active-1": "active:8080"})
	if !ok || got != "active:8080" {
		t.Fatalf("address = %q, %t", got, ok)
	}
}
