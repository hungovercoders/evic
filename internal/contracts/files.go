// References: a schema or a message kept somewhere else. A `$ref` names
// a place in its own document (#/components/schemas/Payment) or in a
// file beside it (../shared/cloudevent.yaml#/CloudEvent), and what it
// finds may refer on from there.

package contracts

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"gopkg.in/yaml.v3"
)

const (
	// mostFiles is how many files the references of one contracts
	// directory may reach, and largestFile how large one may be.
	mostFiles   = 64
	largestFile = 8 << 20
)

// file is a document a reference is read from.
type file struct {
	path string
	doc  map[string]any
}

// files reads the files that references name. A contract is someone
// else's as often as not, and what it refers to ends up in a schema, in
// an error and in what evic mock publishes: so a reference is followed
// only inside root, the repository the contracts directory is in, or
// the directory itself when it is in none. A nil files follows none,
// which is how a document held in memory is read.
type files struct {
	root string
	read map[string]*file // by resolved path
}

// newFiles confines references to the repository dir is in: the nearest
// directory at or above it that holds a .git, or dir itself.
func newFiles(dir string) *files {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	root := abs
	for at := abs; ; at = filepath.Dir(at) {
		if _, err := os.Lstat(filepath.Join(at, ".git")); err == nil {
			root = at
			break
		}
		if at == filepath.Dir(at) {
			break
		}
	}
	return &files{root: root, read: map[string]*file{}}
}

// find resolves a reference made in a file: the file it names, which is
// the same one for #/..., and the pointer within it.
func (f *files) find(from *file, ref string) (*file, string, error) {
	name, pointer, _ := strings.Cut(ref, "#")
	if name == "" {
		return from, pointer, nil
	}
	target, why := f.locate(from, name)
	if why == "" {
		if known, ok := f.read[target]; ok {
			return known, pointer, nil
		}
		var read *file
		if read, why = f.load(target); why == "" {
			return read, pointer, nil
		}
	}
	return nil, "", fmt.Errorf("$ref %q: %s", ref, why)
}

// locate is the path of the file a reference names, with links
// followed, or why it is not one evic reads.
func (f *files) locate(from *file, name string) (target, why string) {
	switch {
	case strings.Contains(name, "://") || strings.HasPrefix(name, "//"):
		return "", "only references within the document (#/...) or to a file beside it are supported"
	case f == nil || from.path == "":
		return "", "a document that is not a file can refer only within itself (#/...)"
	}
	target = filepath.FromSlash(name)
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(from.path), target)
	}
	target, err := filepath.Abs(target)
	if err != nil {
		return "", "is not a path"
	}
	if target, err = filepath.EvalSymlinks(target); err != nil {
		return "", "there is no such file"
	}
	if rel, err := filepath.Rel(f.root, target); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Sprintf("the file is outside %s, which is as far as evic follows a reference: the repository the contracts are in, or their directory when they are in none", f.root)
	}
	return target, ""
}

// load reads a file a reference names for the first time, or says why
// it cannot be used.
func (f *files) load(target string) (read *file, why string) {
	if len(f.read) >= mostFiles {
		return nil, fmt.Sprintf("the contracts refer to more than %d files", mostFiles)
	}
	info, err := os.Stat(target)
	switch {
	case err != nil || !info.Mode().IsRegular():
		return nil, "there is no such file"
	case info.Size() > largestFile:
		return nil, fmt.Sprintf("the file is larger than %d MiB", largestFile>>20)
	}
	raw, err := os.ReadFile(target) //nolint:gosec // confined to the repository the user's contracts are in
	if err != nil {
		return nil, "the file cannot be read"
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil || doc == nil {
		return nil, "the file is not a YAML or JSON object"
	}
	read = &file{path: target, doc: doc}
	f.read[target] = read
	return read, ""
}

// lookup resolves a reference made in a file to what it names, and the
// file that is in.
func (f *files) lookup(from *file, ref string) (any, *file, error) {
	at, pointer, err := f.find(from, ref)
	if err != nil {
		return nil, nil, err
	}
	var node any = at.doc
	if pointer == "" {
		return node, at, nil
	}
	if !strings.HasPrefix(pointer, "/") {
		return nil, nil, fmt.Errorf("$ref %q: only references within the document (#/...) or to a file beside it are supported", ref)
	}
	for _, part := range strings.Split(pointer[1:], "/") {
		part = strings.NewReplacer("~1", "/", "~0", "~").Replace(part)
		obj, ok := node.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf("$ref %q points at nothing", ref)
		}
		if node, ok = obj[part]; !ok {
			return nil, nil, fmt.Errorf("$ref %q points at nothing", ref)
		}
	}
	return node, at, nil
}

// deref follows a node's $ref, if it has one, and reports the file it
// ended in and the reference that led there.
func (f *files) deref(from *file, node any) (map[string]any, *file, string, error) {
	ref := ""
	for range 16 {
		obj, ok := node.(map[string]any)
		if !ok {
			return nil, nil, "", fmt.Errorf("expected an object")
		}
		next, isRef := obj["$ref"].(string)
		if !isRef {
			return obj, from, ref, nil
		}
		target, at, err := f.lookup(from, next)
		if err != nil {
			return nil, nil, "", err
		}
		node, from, ref = target, at, next
	}
	return nil, nil, "", fmt.Errorf("$ref %s goes round in a circle", ref)
}

// compile turns a message payload into a self-contained JSON Schema: each
// schema it references, in its document or another, is copied under $defs.
func (f *files) compile(from *file, payload any) (*jsonschema.Resolved, map[string]any, error) {
	if multi, ok := payload.(map[string]any); ok {
		if format, has := multi["schemaFormat"].(string); has {
			if !strings.Contains(format, "asyncapi") && !strings.Contains(format, "schema+json") && !strings.Contains(format, "schema+yaml") {
				return nil, nil, fmt.Errorf("schemaFormat %q is not supported: evic validates JSON Schema payloads", format)
			}
			payload = multi["schema"]
		}
	}
	b := bundler{files: f, names: map[string]string{}, defs: map[string]any{}}
	root, err := b.rewrite(from, payload)
	if err != nil {
		return nil, nil, err
	}
	top := map[string]any{"allOf": []any{root}}
	if len(b.defs) > 0 {
		top["$defs"] = b.defs
	}
	resolved, err := resolve(top)
	return resolved, top, err
}

// resolve compiles a schema held as plain values.
func resolve(top map[string]any) (*jsonschema.Resolved, error) {
	text, err := json.Marshal(top)
	if err != nil {
		return nil, fmt.Errorf("the payload schema is not JSON-compatible: %w", err)
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(text, &schema); err != nil {
		return nil, err
	}
	return schema.Resolve(nil)
}

type bundler struct {
	files *files
	names map[string]string // file and pointer -> name under $defs
	defs  map[string]any
}

func (b *bundler) rewrite(from *file, node any) (any, error) {
	switch n := node.(type) {
	case map[string]any:
		if ref, ok := n["$ref"].(string); ok {
			name, err := b.define(from, ref)
			if err != nil {
				return nil, err
			}
			return map[string]any{"$ref": "#/$defs/" + name}, nil
		}
		out := make(map[string]any, len(n))
		for k, v := range n {
			r, err := b.rewrite(from, v)
			if err != nil {
				return nil, err
			}
			out[k] = r
		}
		return out, nil
	case []any:
		out := make([]any, len(n))
		for i, v := range n {
			r, err := b.rewrite(from, v)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	}
	return node, nil
}

// define copies the schema a reference names under $defs once, however
// many times it is referenced, itself included. What it refers to in
// turn is read from the file it is in.
func (b *bundler) define(from *file, ref string) (string, error) {
	target, at, err := b.files.lookup(from, ref)
	if err != nil {
		return "", err
	}
	_, pointer, _ := strings.Cut(ref, "#")
	key := at.path + "#" + pointer
	if name, ok := b.names[key]; ok {
		return name, nil
	}
	name := "d" + strconv.Itoa(len(b.names))
	b.names[key] = name
	b.defs[name] = true // holds the place while a recursive schema refers to itself
	def, err := b.rewrite(at, target)
	if err != nil {
		return "", err
	}
	b.defs[name] = def
	return name, nil
}
