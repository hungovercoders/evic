package envelope

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
)

func FuzzRead(f *testing.F) {
	f.Add([]byte(`{"specversion":"1.0","type":"A","source":"s","id":"1","data":{"n":1}}`), "", "")
	f.Add([]byte(`{"detail-type":"A","source":"s","detail":{"n":1}}`), "", "")
	f.Add([]byte(`{"n":1}`), "1.0", "A")
	f.Add([]byte(`not json`), "", "payments.made")
	f.Fuzz(func(t *testing.T, body []byte, version, name string) {
		attrs := map[string]string{broker.AttrSubject: name}
		if version != "" {
			attrs["ce-specversion"], attrs["ce-type"] = version, name
		}
		ev, err := Read(broker.Message{Body: body, Attributes: attrs, Received: time.Unix(0, 0)})
		if err != nil {
			return
		}
		if _, err := json.Marshal(ev); err != nil {
			t.Errorf("an event that cannot be served: %v", err)
		}
	})
}
