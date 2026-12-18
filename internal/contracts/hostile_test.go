package contracts

import (
	"fmt"
	"testing"
)

// hostile is a document with one message, Evil, whose payload is the
// schema given.
func hostile(payload string) []byte {
	return fmt.Appendf(nil, `asyncapi: 3.0.0
info: {title: t, version: 1.0.0}
channels:
  c:
    address: c
    messages:
      Evil: {$ref: '#/components/messages/Evil'}
operations:
  o: {action: send, channel: {$ref: '#/channels/c'}}
components:
  messages:
    Evil:
      payload: {$ref: '#/components/schemas/Evil'}
  schemas:
    Evil: %s
`, payload)
}

// A contract is someone else's document as often as not. One that asks
// for a payload without end, or far too large, gets a small one.
func TestExampleOfASchemaThatAsksTooMuch(t *testing.T) {
	for name, payload := range map[string]string{
		"allOf that holds itself": `{allOf: [{$ref: '#/components/schemas/Evil'}]}`,
		"two billion items":       `{type: array, minItems: 2000000000, items: {type: string}}`,
		"two billion characters":  `{type: string, minLength: 2000000000}`,
		"arrays within arrays": `{type: array, minItems: 300, items: {type: array, minItems: 300,
          items: {type: array, minItems: 300, items: {type: array, minItems: 300, items: {type: integer}}}}}`,
	} {
		set, err := Parse("evil.yaml", hostile(payload))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		data, ok := set.Example("Evil", 0)
		if !ok || len(data) > 1<<20 {
			t.Errorf("%s: built %d bytes, %v", name, len(data), ok)
		}
	}
}

func FuzzExample(f *testing.F) {
	f.Add(`{type: object, required: [a], properties: {a: {type: array, minItems: 3, items: {type: string, minLength: 9}}}}`)
	f.Add(`{allOf: [{$ref: '#/components/schemas/Evil'}]}`)
	f.Add(`{oneOf: [{type: integer, minimum: 3}, {type: 'null'}]}`)
	f.Fuzz(func(t *testing.T, payload string) {
		set, err := Parse("evil.yaml", hostile(payload))
		if err != nil {
			return
		}
		if data, _ := set.Example("Evil", 0); len(data) > 4<<20 {
			t.Errorf("built %d bytes", len(data))
		}
	})
}
