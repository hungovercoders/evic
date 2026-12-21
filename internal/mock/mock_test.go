package mock

import (
	"context"
	"errors"
	"strconv"
	"testing"
)

// A type no contract names is refused and not remembered: asking for
// made-up ones must not grow the mock.
func TestATypeWithNoContractIsNotRemembered(t *testing.T) {
	m := &Mock{}
	m.Listening("http://127.0.0.1:1")
	for i := range 50 {
		if _, err := m.Publish(context.Background(), "Made-up-"+strconv.Itoa(i), nil); !errors.Is(err, ErrNoContract) {
			t.Fatalf("publishing a made-up type: %v", err)
		}
	}
	if len(m.rounds) != 0 {
		t.Errorf("%d made-up types remembered", len(m.rounds))
	}
}
