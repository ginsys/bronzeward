package secretgen

import (
	"encoding"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// The tokens the fill writes for a list row and for a map key. A leaf path read back from the
// machinery names them, and both become the wildcard token "*" (see wildcard in generate.go).
const (
	rowToken = "0"
	keyToken = "bwkey"
	// sentinel is the start of every text the fill writes. It is an obvious synthetic string, never
	// a credential, and the path it fills follows it so a leaf is traceable in a failure.
	sentinel = "SENTINEL-"
)

// texts are the candidate texts for a type that parses its own text (an address, a prefix, a
// duration, a port pair, a hardware address, a hex or base64 string). The first one the type
// accepts is used. A disk size is the one type parsed by an older YAML hook; see sizes.
var texts = []string{"10.0.0.1", "10.0.0.0/24", "1s", "00ab00ab", "c2VudGluZWw=", "192.0.2.1:51820", "00:11:22:33:44:55", "value", "1"}

// hooks are the candidate texts for a type with its own older-style YAML parser, which asks for a
// string or for a struct of strings: a base64 text (a certificate and a key), a disk size, a port.
var hooks = []string{"c2VudGluZWw=", "10GB", "80-90", "1s"}

// setStrings sets target, a pointer to a string or to a struct whose exported fields are strings.
func setStrings(target any, c string) error {
	v := reflect.ValueOf(target)
	if v.Kind() != reflect.Ptr || v.IsNil() {
		return errors.New("not a pointer")
	}
	e := v.Elem()
	switch e.Kind() {
	case reflect.String:
		e.SetString(c)
		return nil
	case reflect.Struct:
		for i := 0; i < e.NumField(); i++ {
			if f := e.Field(i); f.CanSet() && f.Kind() == reflect.String {
				f.SetString(c)
			}
		}
		return nil
	}
	return errors.New("not text")
}

// values are the numbers an enum is tried at: the first sixty-four, and the two VLAN protocol numbers.
var values = func() []int64 {
	v := make([]int64, 0, 66)
	for i := int64(0); i < 64; i++ {
		v = append(v, i)
	}
	return append(v, 0x8100, 0x88a8)
}()

// setNot records a field the fill could not set.
type setNot struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// filler sets every field of a typed document that has a YAML name, and records the ones it cannot.
//
// Every node it fills has two paths. The shown one writes "*" for a list row and a map key; the concrete
// one writes the tokens the fill really wrote (rowToken, keyToken). nodes maps the concrete path of each
// node to its shown path, so a leaf the machinery reports is turned into its shown path by where the fill
// put things, and never by what a token spells (a field may be named "0" or "bwkey").
type filler struct {
	notSet    []setNot
	seen      map[reflect.Type]int
	nodes     map[string]string
	ambiguous bool // two nodes with one concrete path and two shown paths
	off       bool // booleans are set to false
	free      any  // what a free-form field is set to; nil: recorded as not set
}

func newFiller() *filler { return &filler{seen: map[reflect.Type]int{}, nodes: map[string]string{}} }

func (f *filler) record(concrete, shown string) {
	if prev, ok := f.nodes[concrete]; ok && prev != shown {
		f.ambiguous = true
	}
	f.nodes[concrete] = shown
}

// wildcard turns a leaf path of the compiler ("doc[0]/a/0/b/c") into the list's form ("/a/*/b/c"): the
// document index goes, and the longest filled node the path starts with gives its shown path. What follows
// that node is a name a marshaller wrote below it and is kept as it is.
func (f *filler) wildcard(p string) (string, bool) {
	rest, ok := strings.CutPrefix(p, "doc[0]")
	if !ok || !strings.HasPrefix(rest, "/") {
		return "", false
	}
	for cut := len(rest); cut > 0; {
		if shown, ok := f.nodes[rest[:cut]]; ok {
			return shown + rest[cut:], true
		}
		cut = strings.LastIndex(rest[:cut], "/")
	}
	return "", false
}

func (f *filler) skip(path, reason string) {
	if path == "" {
		path = "/"
	}
	f.notSet = append(f.notSet, setNot{Path: path, Reason: reason})
}

// maxDepth bounds the walk; a type that contains itself is cut earlier, by the count of times a type
// is seen on one path (two).
const maxDepth = 60

// fill sets v. path is its shown path and concrete its concrete one (see filler).
func (f *filler) fill(v reflect.Value, path, concrete string, depth int) {
	if depth > maxDepth {
		f.skip(path, "deeper than the fill goes")
		return
	}
	if concrete != "" {
		f.record(concrete, path)
	}
	t := v.Type()
	if t.Kind() == reflect.Ptr || t.Kind() == reflect.Struct {
		if f.seen[t] >= 2 {
			f.skip(path, "a type that contains itself")
			return
		}
		f.seen[t]++
		defer func() { f.seen[t]-- }()
	}
	if t.Kind() != reflect.Ptr && v.CanAddr() && f.special(v, path) {
		return
	}
	switch t.Kind() {
	case reflect.Ptr:
		n := reflect.New(t.Elem())
		f.fill(n.Elem(), path, concrete, depth+1)
		v.Set(n)
	case reflect.Struct:
		f.fields(v, path, concrete, depth)
	case reflect.Slice:
		s := reflect.MakeSlice(t, 1, 1)
		f.fill(s.Index(0), path+"/*", concrete+"/"+rowToken, depth+1)
		v.Set(s)
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			f.skip(path, "a map whose key is not text")
			return
		}
		k := reflect.New(t.Key()).Elem()
		k.SetString(keyToken)
		e := reflect.New(t.Elem()).Elem()
		f.fill(e, path+"/*", concrete+"/"+keyToken, depth+1)
		m := reflect.MakeMap(t)
		m.SetMapIndex(k, e)
		v.Set(m)
	case reflect.String:
		v.SetString(sentinel + strings.TrimPrefix(path, "/"))
	case reflect.Bool:
		v.SetBool(!f.off)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(7)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(7)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1.5)
	case reflect.Interface:
		if f.free != nil && t.NumMethod() == 0 {
			v.Set(reflect.ValueOf(f.free))
			return
		}
		f.skip(path, "a field of interface type "+t.String())
	default:
		f.skip(path, "a field of kind "+t.Kind().String())
	}
}

// topLevel names what a stub already fixes: which document this is.
var topLevel = map[string]bool{"apiVersion": true, "kind": true, "name": true, "version": true}

func (f *filler) fields(v reflect.Value, path, concrete string, depth int) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if !sf.IsExported() {
			continue
		}
		tag := strings.Split(sf.Tag.Get("yaml"), ",")
		name := tag[0]
		if name == "-" {
			continue
		}
		p, c := path+"/"+name, concrete+"/"+name
		for _, o := range tag[1:] {
			if o == "inline" {
				p, c = path, concrete
			}
		}
		if path == "" && topLevel[name] && sf.Type.Kind() == reflect.String {
			continue
		}
		f.fill(v.Field(i), p, c, depth+1)
	}
}

// special sets a value whose type parses its own text. It reports whether the value is settled,
// whether set or recorded as not set.
func (f *filler) special(v reflect.Value, path string) bool {
	p := v.Addr().Interface()
	if _, ok := p.(encoding.TextUnmarshaler); ok {
		switch v.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			if !enum(v) {
				f.skip(path, "a numbered type of "+v.Type().String()+" with no value the fill could set")
			}
			return true
		}
		for _, c := range texts {
			z := reflect.New(v.Type())
			if z.Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(c)) == nil {
				v.Set(z.Elem())
				return true
			}
		}
		if v.Kind() == reflect.String {
			return false
		}
		f.skip(path, "a type of "+v.Type().String()+" that accepts none of the fill's texts")
		return true
	}
	if _, ok := p.(interface{ UnmarshalYAML(func(any) error) error }); ok {
		for _, c := range hooks {
			z := reflect.New(v.Type())
			err := z.Interface().(interface{ UnmarshalYAML(func(any) error) error }).UnmarshalYAML(func(target any) error {
				return setStrings(target, c)
			})
			if err == nil {
				v.Set(z.Elem())
				return true
			}
		}
		f.skip(path, "a type of "+v.Type().String()+" with its own YAML parser that accepts none of the fill's texts")
		return true
	}
	return false
}

// enum sets a numbered type that has names (a text marshaller and unmarshaller) to its first value
// that has a name and reads back as itself.
func enum(v reflect.Value) bool {
	for _, i := range values {
		z := reflect.New(v.Type())
		switch z.Elem().Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			if z.Elem().OverflowInt(i) {
				continue
			}
			z.Elem().SetInt(i)
		default:
			if z.Elem().OverflowUint(uint64(i)) {
				continue
			}
			z.Elem().SetUint(uint64(i))
		}
		m, ok := z.Interface().(encoding.TextMarshaler)
		if !ok {
			m, ok = z.Elem().Interface().(encoding.TextMarshaler)
		}
		if !ok {
			return false
		}
		b, err := m.MarshalText()
		if err != nil {
			continue
		}
		back := reflect.New(v.Type())
		if back.Interface().(encoding.TextUnmarshaler).UnmarshalText(b) == nil && back.Elem().Interface() == z.Elem().Interface() {
			v.Set(back.Elem())
			return true
		}
	}
	return false
}

// describe is the fill's report of a panic, so one kind cannot stop the others.
func describe(r any) string { return fmt.Sprint(r) }
