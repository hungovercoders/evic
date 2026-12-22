package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// errorCases makes evic fail with each catalogue code, by running a real
// command: a code no command can produce is a code that documents
// nothing. The two catch-alls have no case, which is the point of them.
func errorCases(t *testing.T) map[Code][]string {
	dir := t.TempDir()
	notJSON := filepath.Join(dir, "pattern.json")
	_ = os.WriteFile(notJSON, []byte("[]"), 0o600)
	refuse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"__type":"ResourceNotFoundException","message":"Event bus nope does not exist."}`)
	}))
	t.Cleanup(refuse.Close)
	emptyContracts := filepath.Join(dir, "asyncapi")
	_ = os.Mkdir(emptyContracts, 0o750)
	return map[Code][]string{
		CodeFlag:       {"serve", "--nope"},
		CodeContracts:  {"serve", "--contracts", t.TempDir()},
		CodeAddr:       {"serve", "--addr", "not-an-address"},
		CodePattern:    {"serve", "--bus", "b", "--pattern", notJSON},
		CodeInit:       {"init"},
		CodeSkill:      {"skill", "nope"},
		CodeMCP:        {"mcp", "install", dir, "--to", "pattern.json"},
		CodeKafka:      {"serve", "--kafka", "localhost:9092"},
		CodeTerminal:   {"ui"},
		CodeRabbitMQ:   {"serve", "--rabbitmq", "amqp://localhost"},
		CodeNATS:       {"serve", "--subject", "payments.>"},
		CodeCloudflare: {"serve", "--cloudflare-queue", "payments", "--bus", "b"},
		CodeSNS:        {"serve", "--sns", "orders"},
		CodeAWS:        {"serve", "--bus", "b", "--addr", "127.0.0.1:0"},
		CodeOpen:       {"serve", "--bus", "nope", "--addr", "127.0.0.1:0", "@endpoint=" + refuse.URL},
		CodeCheck:      {"check", "--contracts", emptyContracts},
		CodeWrite:      {"init", "--apic", "-C", filepath.Join(dir, "no", "such", "directory")},
	}
}

func TestEveryCodeIsReportedByARealCommand(t *testing.T) {
	cases := errorCases(t)
	for _, entry := range Catalogue {
		args, ok := cases[entry.Code]
		if !ok {
			switch entry.Code {
			case CodeUsage, CodeFailure: // the catch-alls
			case CodeListen: // TestListenFailureIsE203
			case CodeServer: // TestMCP: reported in a tool's result
			default:
				t.Errorf("%s has no case: add a command that reports it", entry.Code)
			}
			continue
		}
		t.Run(string(entry.Code), func(t *testing.T) {
			onAWS(t)
			if entry.Code == CodeAWS {
				t.Setenv("AWS_ACCESS_KEY_ID", "")
			}
			if last := args[len(args)-1]; strings.HasPrefix(last, "@endpoint=") {
				t.Setenv("AWS_ENDPOINT_URL", strings.TrimPrefix(last, "@endpoint="))
				args = args[:len(args)-1]
			}
			code, _, stderr := run(t, append(args, "--json")...)
			var out struct {
				Error, Code, Hint, Docs string
				Exit                    int
			}
			if err := json.Unmarshal([]byte(stderr), &out); err != nil {
				t.Fatalf("stderr is not one JSON object: %s", stderr)
			}
			if out.Code != string(entry.Code) || code != entry.Exit || out.Exit != entry.Exit {
				t.Errorf("got %s exit %d (reported %d), want %s exit %d: %s", out.Code, code, out.Exit, entry.Code, entry.Exit, out.Error)
			}
			if out.Error == "" || out.Hint != entry.Hint || out.Docs != entry.Code.URL() {
				t.Errorf("the error object: %s", stderr)
			}

			// Without --json: the message, then the hint with the code.
			_, _, plain := run(t, args...)
			lines := strings.Split(strings.TrimSpace(plain), "\n")
			if len(lines) != 2 || !strings.HasPrefix(lines[0], "evic: ") || !strings.Contains(lines[1], "("+string(entry.Code)+": ") {
				t.Errorf("the plain error:\n%s", plain)
			}
		})
	}
}

// The queue vanishing under a listening evic ends the run with E203,
// after it has removed what is left.
func TestListenFailureIsE203(t *testing.T) {
	aws := onAWS(t)
	_, _, stderr, wait := start(t, "serve", "--bus", "payments", "--json")
	aws.mu.Lock()
	aws.gone = true
	aws.mu.Unlock()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(stderr.String(), `"code":"E203"`) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if code := wait(); code != exitFailure || !strings.Contains(stderr.String(), `"code":"E203"`) {
		t.Errorf("exit %d, want 1 and E203:\n%s", code, stderr.String())
	}
	if aws.called("DeleteRule") != 1 {
		t.Error("the rule was not removed on the way out")
	}
}

func TestCatalogueIsWellFormed(t *testing.T) {
	seen := map[Code]bool{}
	for _, e := range Catalogue {
		if seen[e.Code] {
			t.Errorf("%s appears twice", e.Code)
		}
		seen[e.Code] = true
		if got, ok := Lookup(e.Code); !ok || got.Title != e.Title {
			t.Errorf("Lookup(%s) = %v", e.Code, got)
		}
	}
	if _, ok := Lookup("E999"); ok {
		t.Error("Lookup found a code that is not in the catalogue")
	}
}
