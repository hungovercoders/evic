package broker

import "testing"

func TestExposed(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": false, "LOCALHOST:4222": false, "127.0.0.1:5672": false, "[::1]:9092": false, "::1": false,
		"broker.example.com:9092": true, "10.0.0.5": true, "nats": true,
	} {
		if got := Exposed(host); got != want {
			t.Errorf("Exposed(%q) = %v, want %v", host, got, want)
		}
	}
	if !Exposed("localhost:9092", "kafka-2:9092") {
		t.Error("one broker elsewhere is enough")
	}
}
