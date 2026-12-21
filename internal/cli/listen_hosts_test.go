package cli

import (
	"reflect"
	"testing"
)

func TestAllowedHostsReadsTheEnvironment(t *testing.T) {
	t.Setenv("EVIC_ALLOWED_HOSTS", "evic.example.com,events.example.com")
	if got, want := allowedHosts(), []string{"evic.example.com", "events.example.com"}; !reflect.DeepEqual(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}
