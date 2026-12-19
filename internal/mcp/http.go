package mcp

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
)

// Path is where Handler serves the protocol.
const Path = "/mcp"

// maxMessage is the most one HTTP request may carry: a tool call is a
// few hundred bytes.
const maxMessage = 4 << 20

// Handler serves the protocol over HTTP, as the specification's
// streamable HTTP transport has it, at Path: a client posts a JSON-RPC
// message and is answered with the response as JSON, or with 202 and
// nothing when the message was a notification. The server keeps no
// session and starts no stream of its own, so GET and DELETE are 405,
// which the specification allows a server that has nothing to push.
//
// When token is not empty every request must carry it as a bearer
// token. Checking where a browser's request came from is the caller's
// job, as it is for evic's own API.
func (s *Server) Handler(token string) http.Handler {
	want := sha256.Sum256([]byte(token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != Path {
			refuse(w, http.StatusNotFound, "the Model Context Protocol endpoint is "+Path)
			return
		}
		if token != "" {
			given, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			got := sha256.Sum256([]byte(given))
			if !ok || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
				w.Header().Set("WWW-Authenticate", "Bearer")
				refuse(w, http.StatusUnauthorized, "a bearer token is required")
				return
			}
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			refuse(w, http.StatusMethodNotAllowed, "post a JSON-RPC message: this server opens no stream and keeps no session")
			return
		}
		if media, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); !strings.EqualFold(strings.TrimSpace(media), "application/json") {
			refuse(w, http.StatusUnsupportedMediaType, "the message must be application/json")
			return
		}
		if asked := r.Header.Get("MCP-Protocol-Version"); asked != "" && !slices.Contains(versions, asked) {
			refuse(w, http.StatusBadRequest, "protocol version "+asked+" is not one this server speaks: "+strings.Join(versions, ", "))
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMessage))
		if err != nil {
			refuse(w, http.StatusRequestEntityTooLarge, "the message is too large")
			return
		}
		answer := s.answer(r, bytes.TrimSpace(body))
		if answer == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(answer)
	})
}

// answer handles one message, or a batch of them as the 2025-03-26
// revision allowed; nil when nothing in it wanted an answer.
func (s *Server) answer(r *http.Request, body []byte) any {
	if !bytes.HasPrefix(body, []byte("[")) {
		if resp := s.handle(r.Context(), body); resp != nil {
			return resp
		}
		return nil
	}
	var batch []json.RawMessage
	if err := json.Unmarshal(body, &batch); err != nil || len(batch) == 0 {
		return &response{Version: "2.0", ID: json.RawMessage("null"), Error: &rpcError{codeInvalid, "the batch is not a list of JSON-RPC messages"}}
	}
	var answers []*response
	for _, message := range batch {
		if resp := s.handle(r.Context(), message); resp != nil {
			answers = append(answers, resp)
		}
	}
	if answers == nil {
		return nil
	}
	return answers
}

// refuse answers a request the transport itself turns away, before any
// JSON-RPC message is read.
func refuse(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(response{Version: "2.0", ID: json.RawMessage("null"), Error: &rpcError{codeInvalid, message}})
}
