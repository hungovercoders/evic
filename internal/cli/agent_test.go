package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mcpSession runs evic mcp over the given lines of input and returns the
// result of each answer, by request id.
func mcpSession(t *testing.T, url string, lines ...string) map[float64]map[string]any {
	t.Helper()
	var out, errs safeBuffer
	a := New()
	a.Stdout, a.Stderr, a.Stdin = &out, &errs, strings.NewReader(strings.Join(lines, "\n")+"\n")
	if code := a.Run([]string{"mcp", "--url", url}); code != exitOK {
		t.Fatalf("evic mcp exited %d: %s", code, errs.String())
	}
	answers := map[float64]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var msg struct {
			ID     float64
			Result map[string]any
		}
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			t.Fatalf("stdout holds a line that is not a protocol message: %s", line)
		}
		answers[msg.ID] = msg.Result
	}
	return answers
}

func call(id int, tool, arguments string) string {
	return `{"jsonrpc":"2.0","id":` + string(rune('0'+id)) + `,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + arguments + `}}`
}

func TestMCP(t *testing.T) {
	url, _, _, wait := start(t, "serve", "--quiet")
	defer wait()
	send(t, "POST", url+"/v1/ingest", settled)
	eventually(t, "the event is held", func() bool {
		_, body := send(t, "GET", url+"/v1/events", "")
		return strings.Contains(body, `"count":1`)
	})

	got := mcpSession(t, url,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		call(3, "health", `{}`),
		call(4, "events", `{"type":"PaymentSettled","where":["data.paymentId:p-1a"]}`),
		call(5, "events", `{"type":"PaymentFailed","absent":"10ms"}`),
		call(6, "events", `{"where":["nonsense"]}`),
		call(7, "mock", `{}`))

	if info := got[1]["serverInfo"].(map[string]any); info["name"] != "evic" || !strings.Contains(got[1]["instructions"].(string), "cursor") {
		t.Errorf("initialize: %v", got[1])
	}
	var names []string
	for _, tool := range got[2]["tools"].([]any) {
		names = append(names, tool.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "events,health,mock" {
		t.Errorf("the tools are %v", names)
	}
	if health := got[3]["structuredContent"].(map[string]any); health["status"] != "ok" || health["adapter"] != "webhook" || got[3]["isError"] != false {
		t.Errorf("health: %v", got[3])
	}
	found := got[4]["structuredContent"].(map[string]any)
	if found["count"] != float64(1) || found["cursor"] == "" || found["events"].([]any)[0].(map[string]any)["id"] != "e-1" {
		t.Errorf("events: %v", found)
	}
	if absent := got[5]["structuredContent"].(map[string]any)["absent"].(map[string]any); absent["held"] != true {
		t.Errorf("an absent window: %v", got[5])
	}
	// An evic serve is not a mock, and the tool says what would be.
	if plain := got[7]; plain["isError"] != true || plain["structuredContent"].(map[string]any)["error"].(map[string]any)["code"] != "not-a-mock" {
		t.Errorf("mock on evic serve: %v", plain)
	}
	// evic refusing the question is a tool error carrying evic's own body.
	refused := got[6]
	if refused["isError"] != true || refused["structuredContent"].(map[string]any)["error"].(map[string]any)["code"] != "bad-where" {
		t.Errorf("a bad where: %v", refused)
	}
}

// The mock tool lists what an evic mock can publish and has it publish
// one, which the events tool then finds.
func TestMCPMock(t *testing.T) {
	url, _, _, wait := start(t, "mock", "--contracts", mockContracts, "--every", "0", "--quiet")
	defer wait()
	got := mcpSession(t, url,
		call(1, "mock", `{}`),
		call(2, "mock", `{"type":"OrderShipped","data":{"orderId":"o-9"}}`),
		call(3, "events", `{"type":"OrderShipped","where":["data.orderId:o-9"],"absent":"2s"}`),
		call(4, "mock", `{"type":"NoSuchEvent"}`),
		call(5, "mock", `{"data":{"orderId":"o-9"}}`))

	types := got[1]["structuredContent"].(map[string]any)["types"].([]any)
	if first := types[0].(map[string]any); len(types) != 3 || first["type"] != "OrderPlaced" || first["valid"] != true || got[1]["isError"] != false {
		t.Errorf("listing: %v", got[1])
	}
	event := got[2]["structuredContent"].(map[string]any)["event"].(map[string]any)
	if event["id"] != "mock-1" || event["data"].(map[string]any)["orderId"] != "o-9" || event["data"].(map[string]any)["carrier"] != "Royal Mail" {
		t.Errorf("publishing: %v", got[2])
	}
	if found := got[3]["structuredContent"].(map[string]any); found["count"] != float64(1) {
		t.Errorf("the published event was not heard: %v", found)
	}
	if refused := got[4]; refused["isError"] != true || refused["structuredContent"].(map[string]any)["error"].(map[string]any)["code"] != "bad-type" {
		t.Errorf("a type no contract has: %v", refused)
	}
	if stray := got[5]; stray["isError"] != true || stray["structuredContent"].(map[string]any)["error"].(map[string]any)["code"] != "bad-type" {
		t.Errorf("data without type: %v", got[5])
	}
}

func TestMCPSaysWhenEvicIsNotThere(t *testing.T) {
	got := mcpSession(t, "http://127.0.0.1:1", call(1, "health", `{}`))
	result := got[1]["structuredContent"].(map[string]any)
	if got[1]["isError"] != true || result["code"] != string(CodeServer) || !strings.Contains(result["error"].(string), "not reachable at http://127.0.0.1:1") {
		t.Errorf("an unreachable evic: %v", got[1])
	}
}

func TestSkill(t *testing.T) {
	code, stdout, _ := run(t, "skill")
	if code != exitOK || !strings.HasPrefix(stdout, "---\nname: evic\n") {
		t.Errorf("skill: exit %d %.60q", code, stdout)
	}
	code, stdout, _ = run(t, "skill", "--json")
	var out struct {
		Name   string
		Files  map[string]string
		Skills []string
	}
	if code != exitOK || json.Unmarshal([]byte(stdout), &out) != nil || out.Name != "evic" || strings.Join(out.Skills, " ") != "evic event-design event-security" ||
		out.Files["SKILL.md"] == "" || !strings.Contains(out.Files["references/cheatsheet.md"], "# Cheat sheet") {
		t.Errorf("skill --json: exit %d %.200s", code, stdout)
	}

	code, stdout, _ = run(t, "skill", "event-design")
	if code != exitOK || !strings.HasPrefix(stdout, "---\nname: event-design\n") {
		t.Errorf("skill event-design: exit %d %.60q", code, stdout)
	}

	// Naming a skill installs that one and no other.
	one := t.TempDir()
	if code, _, stderr := run(t, "skill", "install", "event-design", "-C", one); code != exitOK {
		t.Fatalf("install event-design: exit %d %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(one, ".claude", "skills", "evic")); err == nil {
		t.Error("installing one skill wrote another")
	}
	if _, err := os.Stat(filepath.Join(one, ".agents", "skills", "event-design", "references", "asyncapi.md")); err != nil {
		t.Errorf("install event-design: %v", err)
	}

	// With no name it is the whole pack.
	dir := t.TempDir()
	code, stdout, stderr := run(t, "skill", "install", "-C", dir)
	if code != exitOK || !strings.Contains(stdout, filepath.Join(dir, ".claude", "skills", "evic")) || !strings.Contains(stdout, filepath.Join(dir, ".agents", "skills", "event-design")) {
		t.Fatalf("install: exit %d %s %s", code, stdout, stderr)
	}
	for _, base := range SkillDirs {
		for _, file := range []string{filepath.Join("evic", "SKILL.md"), filepath.Join("evic", "references", "cheatsheet.md"), filepath.Join("event-design", "SKILL.md"), filepath.Join("event-design", "references", "envelopes.md")} {
			if _, err := os.Stat(filepath.Join(dir, base, file)); err != nil {
				t.Errorf("install did not write %s under %s", file, base)
			}
		}
	}
	// It leaves an installed skill alone, and writes nothing at all.
	mine := filepath.Join(dir, ".claude", "skills", "evic", "SKILL.md")
	_ = os.WriteFile(mine, []byte("edited"), 0o600)
	if code, _, stderr := run(t, "skill", "install", "-C", dir); code != exitUsage || !strings.Contains(stderr, "--force") {
		t.Errorf("a second install: exit %d %s", code, stderr)
	}
	if got, _ := os.ReadFile(mine); string(got) != "edited" {
		t.Error("a refused install overwrote the skill")
	}
	code, stdout, _ = run(t, "skill", "install", "-C", dir, "--force", "--json")
	var installed struct {
		Name    string
		Skills  []string
		Written []string
	}
	if code != exitOK || json.Unmarshal([]byte(stdout), &installed) != nil || installed.Name != "evic" || len(installed.Skills) != 3 || len(installed.Written) != 16 {
		t.Errorf("install --force --json: exit %d %s", code, stdout)
	}
	if got, _ := os.ReadFile(mine); string(got) == "edited" {
		t.Error("--force did not replace the skill")
	}
}

// server.json is evic's listing in the MCP registry, which release.yml
// publishes. The registry refuses a listing whose image does not carry
// its name, and an MCP client starts the server from what it says: both
// have to agree with the image goreleaser builds and the command evic has.
func TestMCPRegistryListing(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "server.json"))
	if err != nil {
		t.Fatal(err)
	}
	var listing struct {
		Name, Description, Version string
		Packages                   []struct {
			RegistryType, Identifier string
			Transport                struct{ Type string }
			PackageArguments         []struct{ Type, Name, Value string }
		}
	}
	if err := json.Unmarshal(raw, &listing); err != nil {
		t.Fatal(err)
	}
	if n := len(listing.Description); n == 0 || n > 100 {
		t.Errorf("the description is %d characters: the registry takes 1 to 100", n)
	}
	goreleaser, err := os.ReadFile(filepath.Join("..", "..", ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if label := "io.modelcontextprotocol.server.name: " + listing.Name + "\n"; !strings.Contains(string(goreleaser), label) {
		t.Errorf(".goreleaser.yaml does not label the image %q: the registry will refuse the listing", strings.TrimSpace(label))
	}
	if len(listing.Packages) != 1 {
		t.Fatalf("%d packages, want the image", len(listing.Packages))
	}
	pkg := listing.Packages[0]
	image, _, _ := strings.Cut(pkg.Identifier, ":")
	if pkg.RegistryType != "oci" || pkg.Transport.Type != "stdio" || !strings.Contains(string(goreleaser), "images: ["+image+"]") {
		t.Errorf("the package %s (%s, %s) is not the image goreleaser pushes", pkg.Identifier, pkg.RegistryType, pkg.Transport.Type)
	}
	// release.yml sets both from the tag; in the repository they are 0.0.0.
	if listing.Version != "0.0.0" || pkg.Identifier != image+":0.0.0" {
		t.Errorf("version %q and image %q: both are left at 0.0.0 for release.yml to set", listing.Version, pkg.Identifier)
	}
	// What the listing has a client run is a command evic takes.
	args := []string{}
	for _, a := range pkg.PackageArguments {
		if a.Type == "positional" {
			args = append(args, a.Value)
			continue
		}
		args = append(args, a.Name, "http://127.0.0.1:1")
	}
	if strings.Join(args, " ") != "mcp --url http://127.0.0.1:1" {
		t.Fatalf("the listing runs evic %s", strings.Join(args, " "))
	}
	a := New()
	a.Stdin, a.Stdout, a.Stderr = strings.NewReader(""), &safeBuffer{}, &safeBuffer{}
	if code := a.Run(args); code != exitOK {
		t.Errorf("evic %s exited %d", strings.Join(args, " "), code)
	}
}
