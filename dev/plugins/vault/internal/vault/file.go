// Package vault reads and edits vault files: named sets of environment
// variables kept as YAML. No error here carries a value.
package vault

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// File is one vault file.
type File struct {
	Description, Account string
	Vars                 []Var // in file order
}

// Var is a variable of a vault: a literal value, an encrypted one or an op:// reference.
type Var struct{ Name, Value string }

// ErrNoVar is returned when the vault does not have the variable.
var ErrNoVar = errors.New("variable not found")

// NamePattern is the form of the name of a vault.
const NamePattern = `^[a-z0-9][a-z0-9-]*$`

// ErrName is returned for a name out of that form. It does not repeat the name,
// which may be a value typed out of place.
var ErrName = errors.New("invalid vault name: use lowercase letters, digits and hyphens")

// MaxSize is the limit in bytes of a vault file and of what is read into one. No
// vault comes near it, and a repository cannot make a read take all memory.
const MaxSize = 1 << 20

// VarError is a variable, with a valid name, that a vault cannot hold.
type VarError struct{ Name, Reason string }

func (e VarError) Error() string { return "variable " + e.Name + ": " + e.Reason }

var (
	vaultName = regexp.MustCompile(NamePattern)
	varName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	yamlLine  = regexp.MustCompile(`^yaml: line (\d+):`)
	yamlAlias = regexp.MustCompile(`(?s)^yaml: unknown anchor '(.*)' referenced$`)
	nameStart = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*`)
)

// ValidName reports whether s can name a vault.
func ValidName(s string) bool { return vaultName.MatchString(s) }

// ValidVarName reports whether s has the form of the name of a variable.
func ValidVarName(s string) bool { return varName.MatchString(s) }

// CheckVar tells why a vault cannot hold the variable.
func CheckVar(name, value string) error {
	switch {
	case !varName.MatchString(name):
		return errors.New("invalid variable name" + shownName(name))
	case strings.HasPrefix(name, "MB_"):
		return VarError{name, "names starting with MB_ are reserved"}
	case strings.ContainsRune(value, 0):
		return VarError{name, "value has a NUL character"}
	// The YAML writer would store it as base64, which reads back as another value.
	case !utf8.ValidString(value):
		return VarError{name, "value is not valid UTF-8"}
	// op expands variables inside a reference, so it could point somewhere else.
	case IsRef(value) && strings.Contains(value, "$"):
		return VarError{name, "an op:// reference cannot have a $"}
	}
	return nil
}

// shownName is what an error may say of an invalid name, which can hold the
// value, as in NAME=value: only what comes before "=" or ":".
func shownName(name string) string {
	start := nameStart.FindString(name)
	if start == "" || len(start) == len(name) || !strings.ContainsRune("=:", rune(name[len(start)])) {
		return ""
	}
	return fmt.Sprintf(" %q", start+"...")
}

// Parse reads a vault file. An unknown field is an error.
func Parse(data []byte) (File, error) {
	_, f, err := parse(data)
	return f, err
}

// SetVar returns data with the variable set, keeping comments and order. Nil
// data starts a new file.
func SetVar(data []byte, name, value string) ([]byte, error) {
	if err := CheckVar(name, value); err != nil {
		if shownName(name) != "" && name[len(nameStart.FindString(name))] == '=' {
			err = fmt.Errorf("%w: type the name and the value as two words", err)
		}
		return nil, err
	}
	doc, want, err := parse(data)
	if err != nil {
		return nil, err
	}
	var prefix []byte
	if doc.Kind == 0 {
		// The library drops the comments of a file with nothing else, so they are copied as they are.
		if prefix = data; len(prefix) > 0 && prefix[len(prefix)-1] != '\n' {
			prefix = append(slices.Clip(prefix), '\n')
		}
		doc = &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}
	root := doc.Content[0]
	toMapping(root)
	env := lookup(root, "env")
	if env == nil {
		env = &yaml.Node{Kind: yaml.MappingNode}
		root.Content = append(root.Content, text("env"), env)
	}
	toMapping(env)
	if i := slices.IndexFunc(want.Vars, func(v Var) bool { return v.Name == name }); i < 0 {
		want.Vars = append(want.Vars, Var{name, value})
	} else {
		want.Vars[i].Value = value
	}
	node := lookup(env, name)
	if node == nil {
		node = &yaml.Node{}
		env.Content = append(env.Content, text(name), node)
		env.Style = 0
	}
	set := text(value)
	set.HeadComment, set.LineComment, set.FootComment = node.HeadComment, node.LineComment, node.FootComment
	*node = *set
	return write(doc, prefix, want)
}

// UnsetVar returns data without the variable, or ErrNoVar.
func UnsetVar(data []byte, name string) ([]byte, error) {
	if !varName.MatchString(name) {
		return nil, CheckVar(name, "")
	}
	doc, f, err := parse(data)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(f.Vars, func(v Var) bool { return v.Name == name })
	if i < 0 {
		return nil, fmt.Errorf("%q: %w", name, ErrNoVar)
	}
	env := lookup(doc.Content[0], "env")
	env.Content = slices.Delete(env.Content, 2*i, 2*i+2)
	f.Vars = slices.Delete(f.Vars, i, i+1)
	return write(doc, nil, f)
}

// write encodes doc after prefix and refuses the result when it does not read
// back as want: the library writes some hand-written values as other values.
func write(doc *yaml.Node, prefix []byte, want File) ([]byte, error) {
	quoteLineBreaks(doc)
	encoded, err := encode(doc)
	if err != nil {
		return nil, err
	}
	out := append(slices.Clip(prefix), encoded...)
	got, err := Parse(out)
	if err != nil || got.Description != want.Description || got.Account != want.Account || !slices.Equal(got.Vars, want.Vars) {
		return nil, errors.New("cannot change the vault file without changing other values: edit it by hand")
	}
	return out, nil
}

// The block styles of values with line breaks are the ones that do not read back.
func quoteLineBreaks(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && strings.ContainsAny(n.Value, "\r\n") {
		n.Style = yaml.DoubleQuotedStyle
	}
	for _, child := range n.Content {
		quoteLineBreaks(child)
	}
}

// parse walks the nodes by hand: decoding into a struct would quote values in
// its type errors. The returned node has Kind 0 when data holds no document.
func parse(data []byte) (*yaml.Node, File, error) {
	var doc, next yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
		return &doc, File{}, nil
	} else if err != nil {
		return nil, File{}, syntaxError(data, err)
	}
	// Variables of a second document would be silently left out.
	if err := dec.Decode(&next); err == nil {
		return nil, File{}, atLine(next.Line, errors.New("a vault file has only one YAML document"))
	} else if !errors.Is(err, io.EOF) {
		return nil, File{}, syntaxError(data, err)
	}

	var f File
	root := doc.Content[0]
	if isNull(root) {
		return &doc, f, nil
	}
	if root.Kind != yaml.MappingNode {
		return nil, File{}, errors.New("a vault file must be a map")
	}
	err := eachPair(root, "field", func(at *yaml.Node, value *yaml.Node) error {
		key := at.Value
		switch key {
		case "description":
			return decodeText(key, value, &f.Description)
		case "account":
			return decodeText(key, value, &f.Account)
		case "env":
			if isNull(value) {
				return nil
			}
			if value.Kind != yaml.MappingNode {
				return errors.New("env must be a map of variables")
			}
			return eachPair(value, "variable", func(at, v *yaml.Node) error {
				name := at.Value
				// Checked first: the errors below show the name.
				if !varName.MatchString(name) {
					return CheckVar(name, "")
				}
				if v.Kind != yaml.ScalarNode {
					return fmt.Errorf("variable %q: value must be text", name)
				}
				f.Vars = append(f.Vars, Var{name, v.Value})
				return CheckVar(name, v.Value)
			})
		}
		if varName.MatchString(key) {
			return fmt.Errorf("unknown field %q", key)
		}
		return errors.New("unknown field" + shownName(key))
	})
	if err != nil {
		return nil, File{}, err
	}
	return &doc, f, nil
}

// syntaxError keeps only the line: the message of the library can quote the
// file, such as a value starting with "*" read as an unknown anchor.
func syntaxError(data []byte, err error) error {
	if m := yamlLine.FindStringSubmatch(err.Error()); m != nil {
		return fmt.Errorf("invalid YAML at line %s", m[1])
	}
	m := yamlAlias.FindStringSubmatch(err.Error())
	if m == nil {
		for i, line := range bytes.Split(data, []byte("\n")) {
			if !utf8.Valid(line) || bytes.ContainsFunc(line, func(r rune) bool { return unicode.IsControl(r) && r != '\t' && r != '\r' }) {
				return fmt.Errorf("invalid character at line %d", i+1)
			}
		}
		// Otherwise the library leaves the line out only when it is the first one.
		return errors.New("invalid YAML at line 1")
	}
	before, _, found := bytes.Cut(data, []byte("*"+m[1]))
	if !found {
		return errors.New("invalid YAML")
	}
	return fmt.Errorf("invalid YAML (a value that starts with * needs quotes) at line %d", 1+bytes.Count(before, []byte("\n")))
}

type lineError struct {
	line int
	err  error
}

func (e lineError) Error() string { return fmt.Sprintf("%v at line %d", e.err, e.line) }
func (e lineError) Unwrap() error { return e.err }

// atLine adds the line to err, unless something deeper already did.
func atLine(line int, err error) error {
	if err == nil || errors.As(err, new(lineError)) {
		return err
	}
	return lineError{line, err}
}

func eachPair(m *yaml.Node, kind string, fn func(key, value *yaml.Node) error) error {
	seen := map[string]bool{}
	for i := 0; i+1 < len(m.Content); i += 2 {
		key := m.Content[i]
		if key.Kind != yaml.ScalarNode {
			return atLine(key.Line, fmt.Errorf("%s name must be text", kind))
		}
		if seen[key.Value] {
			return atLine(key.Line, fmt.Errorf("repeated %s %q", kind, key.Value))
		}
		seen[key.Value] = true
		if err := fn(key, m.Content[i+1]); err != nil {
			return atLine(key.Line, err)
		}
	}
	return nil
}

func decodeText(field string, node *yaml.Node, into *string) error {
	if isNull(node) {
		return nil
	}
	if node.Kind != yaml.ScalarNode {
		return fmt.Errorf("%s must be text", field)
	}
	*into = node.Value
	return nil
}

func isNull(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.Tag == "!!null" }

// toMapping turns an empty entry ("env:") into a map, keeping its comments.
func toMapping(n *yaml.Node) {
	if n.Kind != yaml.MappingNode {
		n.Kind, n.Tag, n.Value, n.Style = yaml.MappingNode, "", "", 0
	}
}

func lookup(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func text(s string) *yaml.Node {
	n := &yaml.Node{}
	n.SetString(s)
	return n
}

func encode(doc *yaml.Node) ([]byte, error) {
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, errors.New("cannot write the vault file")
	}
	if err := enc.Close(); err != nil {
		return nil, errors.New("cannot write the vault file")
	}
	return b.Bytes(), nil
}
