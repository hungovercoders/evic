// Logging in: SASL's PLAIN and SCRAM mechanisms, the second from RFC
// 5802.

package kafka

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"hash"
	"strconv"
	"strings"
)

const (
	plain    = "PLAIN"
	scram256 = "SCRAM-SHA-256"
	scram512 = "SCRAM-SHA-512"
	// scramRounds is the most key-derivation rounds evic does at a
	// broker's word: a hundred times what Kafka itself asks for, and a
	// second of work at most.
	scramRounds = 1_000_000
)

// login authenticates the connection.
func (c *conn) login(mechanism, user, pass string) error {
	var w writer
	w.str(mechanism)
	r, err := c.call(apiHandshake, w.b, handshake)
	if err != nil {
		return err
	}
	if code := r.int16(); code != 0 {
		var offered []string
		// A broker offers a handful: no more is kept than could be said.
		for n := min(r.count(), maxOffered); n > 0 && r.err == nil; n-- {
			offered = append(offered, r.str())
		}
		if code == 33 && len(offered) > 0 {
			return fmt.Errorf("the broker does not offer %s: it offers %s (set KAFKA_SASL_MECHANISM)", mechanism, strings.Join(offered, ", "))
		}
		return problem(code)
	}
	switch mechanism {
	case scram256:
		return c.scram(sha256.New, user, pass)
	case scram512:
		return c.scram(sha512.New, user, pass)
	}
	_, err = c.authorise([]byte("\x00" + user + "\x00" + pass))
	return err
}

// authorise sends one step of the exchange and returns the broker's.
func (c *conn) authorise(step []byte) ([]byte, error) {
	var w writer
	w.bytes(step)
	r, err := c.call(apiAuthorise, w.b, handshake)
	if err != nil {
		return nil, err
	}
	code, text, answer := r.int16(), r.str(), r.bytes()
	if r.err != nil {
		return nil, r.err
	}
	if code != 0 {
		if text != "" {
			return nil, fmt.Errorf("%w (%s)", problem(code), text)
		}
		return nil, problem(code)
	}
	return answer, nil
}

// scram proves evic knows the password without sending it, and checks
// that the broker knows it too.
func (c *conn) scram(h func() hash.Hash, user, pass string) error {
	seed := make([]byte, 18)
	if _, err := rand.Read(seed); err != nil {
		return err
	}
	nonce := base64.StdEncoding.EncodeToString(seed)
	first := "n=" + strings.NewReplacer("=", "=3D", ",", "=2C").Replace(user) + ",r=" + nonce
	answer, err := c.authorise([]byte("n,," + first))
	if err != nil {
		return err
	}
	fields := scramFields(string(answer))
	salt, err := base64.StdEncoding.DecodeString(fields["s"])
	rounds, _ := strconv.Atoi(fields["i"])
	if err != nil || !strings.HasPrefix(fields["r"], nonce) || rounds < 4096 || rounds > scramRounds {
		return errors.New("the broker's SCRAM challenge cannot be trusted")
	}
	salted, err := pbkdf2.Key(h, pass, salt, rounds, h().Size())
	if err != nil {
		return err
	}
	unproven := "c=biws,r=" + fields["r"]
	message := []byte(first + "," + string(answer) + "," + unproven)
	clientKey := mac(h, salted, []byte("Client Key"))
	stored := h()
	stored.Write(clientKey)
	proof := mac(h, stored.Sum(nil), message)
	for i := range proof {
		proof[i] ^= clientKey[i]
	}
	answer, err = c.authorise([]byte(unproven + ",p=" + base64.StdEncoding.EncodeToString(proof)))
	if err != nil {
		return err
	}
	want := mac(h, mac(h, salted, []byte("Server Key")), message)
	got, err := base64.StdEncoding.DecodeString(scramFields(string(answer))["v"])
	if err != nil || !hmac.Equal(got, want) {
		return errors.New("the broker could not prove it knows the password: it may not be the broker")
	}
	return nil
}

func mac(h func() hash.Hash, key, message []byte) []byte {
	m := hmac.New(h, key)
	m.Write(message)
	return m.Sum(nil)
}

// scramFields splits a SCRAM message into its name=value pairs.
func scramFields(s string) map[string]string {
	out := map[string]string{}
	for _, field := range strings.Split(s, ",") {
		if name, value, ok := strings.Cut(field, "="); ok {
			out[name] = value
		}
	}
	return out
}

// maxOffered is the most SASL mechanisms a refusal is read for.
const maxOffered = 32
