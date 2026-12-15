package warmkit

import (
	"reflect"
	"testing"
)

func TestMirrorConfigActiveIDs(t *testing.T) {
	tests := []struct {
		name string
		cfg  MirrorConfig
		want []string
	}{
		{name: "legacy single", cfg: MirrorConfig{ActiveInstanceID: "active-1"}, want: []string{"active-1"}},
		{name: "multiple", cfg: MirrorConfig{ActiveInstanceID: "active-1", ActiveInstanceIDs: []string{"active-1", "active-2", "active-2", ""}}, want: []string{"active-1", "active-2"}},
		{name: "empty", cfg: MirrorConfig{}, want: nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.cfg.ActiveIDs(); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("ActiveIDs = %v, want %v", got, test.want)
			}
		})
	}
}
