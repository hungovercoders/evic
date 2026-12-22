package cli

import (
	"errors"
	"fmt"
	"strings"
)

// Code identifies a kind of error evic reports. Codes are stable: a
// script or an agent can branch on one, and the site's errors page (generated
// from Catalogue) explains each.
type Code string

// The codes. E1xx is the command line (exit 2); E2xx is evic failing to
// do what a well-formed command asked (exit 1).
const (
	CodeUsage      Code = "E100"
	CodeFlag       Code = "E101"
	CodeContracts  Code = "E102"
	CodeAddr       Code = "E103"
	CodePattern    Code = "E104"
	CodeInit       Code = "E105"
	CodeSkill      Code = "E106"
	CodeNATS       Code = "E107"
	CodeKafka      Code = "E108"
	CodeTerminal   Code = "E109"
	CodeRabbitMQ   Code = "E110"
	CodeSNS        Code = "E111"
	CodeMCP        Code = "E112"
	CodeCloudflare Code = "E113"
	CodeFailure    Code = "E200"
	CodeAWS        Code = "E201"
	CodeOpen       Code = "E202"
	CodeListen     Code = "E203"
	CodeWrite      Code = "E204"
	CodeServer     Code = "E205"
	CodeCheck      Code = "E206"
)

// Entry is one row of the error catalogue.
type Entry struct {
	Code  Code
	Exit  int
	Title string // a few words, e.g. "bad flag or argument"
	Hint  string // one line: what to do about it
	About string // what it means and how it comes about, for the errors page
}

// RepoURL is the repository, and DocsBase the documentation site built
// from website/, whose address website/site.mjs also states (a test in
// scripts/errdocs fails when the two differ).
const (
	RepoURL  = "https://github.com/hungovercoders/evic"
	DocsBase = "https://evic.sh/"
)

// DocsURL is the errors page; an entry's anchor is its code in lower case.
const DocsURL = DocsBase + "errors/"

// URL is the entry's address in the documentation.
func (c Code) URL() string { return DocsURL + "#" + strings.ToLower(string(c)) }

// Catalogue is every code, in order. The errors page is generated from it
// (task docs:errors), so a message and its documentation cannot drift.
var Catalogue = []Entry{
	{CodeUsage, exitUsage, "usage error",
		"The message says what was wrong with the command; evic <command> --help shows what it takes.",
		"A mistake on the command line without a more specific code. It should be rare: if you meet one, the message is worth an issue so it can get a code of its own."},
	{CodeFlag, exitUsage, "bad flag or argument",
		"Check the command's flags with evic <command> --help.",
		"The command line could not be read: an unknown command or flag, a flag given a value of the wrong kind, an argument a command does not take (`evic serve extra`, two buses to `evic tail`), a value out of range such as `--buffer 0`, or a bus flag given an empty value, as `--nats \"$NATS_URL\"` is when the variable is not set."},
	{CodeContracts, exitUsage, "contracts cannot be read",
		"Point --contracts at a directory holding at least one AsyncAPI 3 document (.yaml, .yml or .json).",
		"`evic mock` or `evic check` was given no `--contracts`, which each works from, or `--contracts` names a directory that does not exist, holds no AsyncAPI 3 document, or holds one evic cannot use: not YAML or JSON, an `asyncapi` version other than 3, or a payload schema that does not compile. The message names the file. See [validation](validation.md)."},
	{CodeAddr, exitUsage, "address cannot be bound",
		"Give --addr a host:port that is free; port 0 picks one.",
		"`--addr` is not an address (`host:port`), or the port is taken or not yours to bind. Another `evic serve` on the default `127.0.0.1:4010` is the usual cause: stop it, or give this one `--addr 127.0.0.1:0` and read the port from the first line it logs."},
	{CodePattern, exitUsage, "event pattern cannot be used",
		"Give --pattern a file holding one JSON object, an EventBridge event pattern, together with --bus (or the bus's name, to evic tail).",
		"`--pattern` was given without a bus to filter, names a file that cannot be read, or the file is not a JSON object. evic checks no more than that before it starts; whether EventBridge accepts the pattern is [E202](#e202)."},
	{CodeInit, exitUsage, "nothing written",
		"Say what to write (evic init --apic, or evic init --agents), and pass --force to replace a file that is already there.",
		"`evic init` was given nothing to write, or the file it would write already exists. evic never overwrites a file unless told to: `events.http` is yours to edit once written."},
	{CodeSkill, exitUsage, "skill cannot be installed",
		"evic skill --json lists the skills evic carries; pass --force to replace an installed one.",
		"`evic skill` or `evic skill install` was asked for a skill evic does not carry, or the skill is already installed in the directory and `--force` was not given."},
	{CodeMCP, exitUsage, "MCP configuration cannot be written",
		"Mend or move the file the message names, or name another under the project with --to.",
		"`evic mcp install`, or `evic init`, found an MCP configuration it will not rewrite: the file is not a JSON object, its `mcpServers` is not one, it is a symbolic link, or `--to` names a file outside the project. evic keeps the other servers in the file, so it has to be able to read them."},
	{CodeNATS, exitUsage, "NATS server or subject cannot be used",
		"Give --nats an address such as nats://localhost:4222, and --subject a NATS subject such as payments.> with it.",
		"`--nats` is not an address evic can use (`nats://host:port` or `tls://host:port`, with an optional `user:password@` or `token@` before the host), `--subject` is not a NATS subject or was given without `--nats`, `--nats` was given together with a bus, or the file `NATS_CA` names cannot be read. Nothing has been connected to when this is reported; a server that cannot be reached or refuses evic is [E202](#e202). See [listening on NATS](cli.md#listening-on-nats)."},
	{CodeKafka, exitUsage, "Kafka cluster or topic cannot be used",
		"Give --kafka a broker such as localhost:9092, and --topic a topic to read with it.",
		"`--kafka` is not a list of brokers evic can use (`host:port` or `tls://host:port`, separated by commas), no `--topic` was given with it or one is not a name Kafka allows, `--topic` was given without `--kafka`, `--kafka` was given together with a bus, `--nats` or `--subject`, `KAFKA_SASL_MECHANISM` is not one evic speaks, or the file `KAFKA_CA` names cannot be read. Nothing has been connected to when this is reported; a cluster that cannot be reached, refuses evic or has no such topic is [E202](#e202). See [listening on Kafka](cli.md#listening-on-kafka)."},
	{CodeTerminal, exitUsage, "not a terminal",
		"Run evic ui in a terminal; in a script or a pipeline use evic serve, or evic tail for JSON lines.",
		"`evic ui` (or `evic demo --ui`, the same screen) draws on a terminal and reads keys from one, and its input or output is something else: a pipe, a file, a CI job. It is the one command that is interactive, and it has no `--json`. Everything it shows is there without it: `evic serve` logs each event and answers at `/v1/events`, and `evic tail` prints each as a line of JSON."},
	{CodeRabbitMQ, exitUsage, "RabbitMQ broker or exchange cannot be used",
		"Give --rabbitmq an address such as amqp://localhost, and --exchange an exchange to bind to with it.",
		"`--rabbitmq` is not an address evic can use (`amqp://host:port/vhost` or `amqps://host:port/vhost`, with an optional `user:password@` before the host), no `--exchange` was given with it or one is the default exchange, which cannot be bound to, a name is longer than the 255 bytes AMQP allows, `--exchange` or `--routing-key` was given without `--rabbitmq`, `--rabbitmq` was given together with a bus, `--nats`, `--kafka`, `--subject` or `--topic`, or the file `RABBITMQ_CA` names cannot be read. Nothing has been connected to when this is reported; a broker that cannot be reached, refuses evic or has no such exchange is [E202](#e202). See [listening on RabbitMQ](cli.md#listening-on-rabbitmq)."},
	{CodeSNS, exitUsage, "SNS topic cannot be used",
		"Give --sns a topic's ARN, such as arn:aws:sns:eu-west-2:123456789012:orders, and no other bus with it.",
		"`--sns` is not a topic's ARN (a name alone does not say whose account the topic is in), or it was given together with a bus, `--nats`, `--kafka` or `--rabbitmq`, or with a flag that chooses on one of them. Nothing has been created when this is reported; a topic that does not exist or may not be subscribed to is [E202](#e202). See [listening on an SNS topic](cli.md#listening-on-an-sns-topic)."},
	{CodeCloudflare, exitUsage, "Cloudflare queue cannot be used",
		"Give --cloudflare-queue a queue's name, set CLOUDFLARE_ACCOUNT_ID and CLOUDFLARE_API_TOKEN, and give no other bus with it.",
		"`--cloudflare-queue` is not a queue's name or ID, `CLOUDFLARE_ACCOUNT_ID` or `CLOUDFLARE_API_TOKEN` is not set or is not what its name says, `CLOUDFLARE_API_BASE_URL` is not an address or would send the token unencrypted to another machine, or the flag was given together with a bus, `--sns`, `--nats`, `--kafka` or `--rabbitmq`, or with a flag that chooses on one of them. Nothing has been asked of Cloudflare when this is reported; a queue that does not exist, a token Cloudflare refuses or a queue that is not set up to be pulled is [E202](#e202)."},
	{CodeFailure, exitFailure, "failed",
		"The message says what went wrong; if it is unclear, please open an issue.",
		"evic could not do what was asked, without a more specific code. It should be rare: if you meet one, the message is worth an issue so it can get a code of its own."},
	{CodeAWS, exitFailure, "AWS settings are incomplete",
		"Set AWS_REGION, and AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY or static keys in the shared credentials file.",
		"`--bus` and `--sns` need to know where AWS is and who evic is to it, and something is missing or unusable: no credentials, no region, a CA bundle that cannot be read, or a topic in a region other than the one evic is set to. evic reads the standard `AWS_*` variables and the shared credentials and config files, static keys only: SSO, assumed roles and instance roles are not read, and `eval \"$(aws configure export-credentials --format env)\"` bridges them. Nothing has been created when this is reported. See [listening on a bus](cli.md#listening-on-a-bus)."},
	{CodeOpen, exitFailure, "could not start listening",
		"Check the bus's name and region, or the server's address and the topic or exchange, and the credentials and permissions the message names; evic has removed what it created.",
		"The adapter could not be opened. With `--nats` that is the server not answering at that address, refusing evic's credentials or its subscription, or not offering the TLS that `tls://` asks for; the message carries the server's own words. With `--kafka` that is no broker answering, a broker refusing the username and password, a topic that does not exist or may not be read, or a partition without a leader. With `--rabbitmq` that is the broker not answering, refusing the username and password or the virtual host, or having no such exchange; the message carries the broker's own words. With `--cloudflare-queue` that is the account having no such queue, Cloudflare refusing the token, which needs Queues read and write, or the queue not being one to pull: a Worker consumes it, or it has no pull consumer (`wrangler queues consumer http add` gives it one). With `--bus` that is AWS refusing a call (the bus does not exist in this account and region, the credentials are wrong or lack a permission, the event pattern is not one EventBridge accepts), the endpoint not answering, or the rule not delivering a probe event to its queue within a minute. With `--sns` that is AWS refusing a call: the topic does not exist, or the credentials may not subscribe to it or create a queue. The message carries AWS's own error code. evic removes what it created before it reports this; if that failed too, the message says so and names what to look for."},
	{CodeListen, exitFailure, "stopped listening",
		"Start evic again, with --reconnect if the bus is expected to come and go; if it keeps happening, the message says which call failed.",
		"evic was listening and had to stop. With `--nats` the connection to the server ended: evic does not reconnect unless asked, because events published while it was away would be missing without a word. With `--kafka` a broker's connection ended, a partition's leader moved, or a message is compressed with zstd, which evic does not read. With `--rabbitmq` the connection ended, the broker closed it, or evic's queue was deleted, which goes with the connection. With `--cloudflare-queue` three pulls in a row failed, or three acknowledgements, or Cloudflare refused one outright: the queue was deleted, its pull consumer removed or the token revoked. With `--reconnect` evic listens again and records what it missed, and this is reported only when the bus did not come back in the time the flag gives: see [reconnecting](cli.md#reconnecting). With `--bus` or `--sns`, three polls of the queue in a row failed, the queue was deleted underneath it, or a message could not be deleted. evic removes what it created on the way out. Events published while it was not listening were not caught."},
	{CodeWrite, exitFailure, "file cannot be written",
		"Check the directory exists and is yours to write to.",
		"A file evic was asked to write could not be: `events.http` for `evic init --apic`, or a skill for `evic skill install`. The message carries the operating system's reason."},
	{CodeServer, exitFailure, "evic is not reachable",
		"Start evic serve, or point --url at where it is listening.",
		"A tool of `evic mcp` could not reach the `evic serve` it asks, at `--url`, or what answered there was not evic. It is reported in the tool's result, with this code, so the agent can start evic and call again; `evic mcp` itself keeps running."},
	{CodeCheck, exitFailure, "check found problems",
		"Each line names a file, what is wrong there and the rule it broke; fix those, or leave out --strict if only warnings remain.",
		"`evic check` read the contracts, and the project if `-C` named one, and found an error: a document evic cannot use, an example that breaks its own schema, a condition evic would refuse. With `--strict` a warning is enough, such as a type no contract has a message for. The findings are on stdout, one a line, or under `findings` with `--json`. See [`evic check`](cli.md#evic-check)."},
}

// Lookup returns a code's entry.
func Lookup(c Code) (Entry, bool) {
	for _, e := range Catalogue {
		if e.Code == c {
			return e, true
		}
	}
	return Entry{}, false
}

// codedError is an error with its catalogue code.
type codedError struct {
	code Code
	msg  string
	err  error // what it wraps, if anything
}

func (e *codedError) Error() string { return e.msg }
func (e *codedError) Unwrap() error { return e.err }

// usagef is a mistake on the command line: its code is an E1xx.
func usagef(code Code, format string, args ...any) error { return coded(code, format, args...) }

// failf is evic failing to do what was asked: its code is an E2xx. A %w
// in the format keeps the cause for errors.Is.
func failf(code Code, format string, args ...any) error { return coded(code, format, args...) }

func coded(code Code, format string, args ...any) error {
	wrapped := fmt.Errorf(format, args...)
	return &codedError{code: code, msg: wrapped.Error(), err: errors.Unwrap(wrapped)}
}

// entryFor finds the catalogue entry for whatever a command returned: its
// own code, cobra's complaints as a bad flag, anything else as a failure.
func entryFor(err error) Entry {
	code := CodeFailure
	var known *codedError
	switch {
	case errors.As(err, &known):
		code = known.code
	case isCobraUsage(err):
		code = CodeFlag
	}
	entry, _ := Lookup(code)
	return entry
}
