package places

import (
	"iter"
	"slices"
	"strings"
)

// blocks is every key that k is inside of, the nearest first.
func (k Key) blocks() iter.Seq[Key] {
	return func(yield func(Key) bool) {
		for p := k.Pointer; p != ""; {
			p = p[:max(0, strings.LastIndexByte(p, '/'))]
			if !yield(Key{Document: k.Document, Pointer: p}) {
				return
			}
		}
	}
}

// Meeting is the keys of sorted that meet k, in their order.
func Meeting(sorted []Key, k Key) (out []Key) {
	for b := range k.blocks() {
		if _, ok := slices.BinarySearchFunc(sorted, b, Key.compare); ok {
			out = append(out, b)
		}
	}
	slices.Reverse(out) // the outermost sorts first
	if _, ok := slices.BinarySearchFunc(sorted, k, Key.compare); ok {
		out = append(out, k)
	}
	return append(out, insideOf(sorted, k)...)
}

// Set is some keys, asked whether a key meets one of them.
type Set struct{ at, around map[Key]bool }

// SetOf is the set of keys.
func SetOf(keys iter.Seq[Key]) Set {
	s := Set{map[Key]bool{}, map[Key]bool{}}
	for k := range keys {
		s.add(k)
	}
	return s
}

func (s Set) add(k Key) {
	s.at[k] = true
	for b := range k.blocks() {
		s.around[b] = true
	}
}

// Meets reports whether k is one of the set, is inside one or is a block around one.
func (s Set) Meets(k Key) bool {
	if s.at[k] || s.around[k] {
		return true
	}
	for b := range k.blocks() {
		if s.at[b] {
			return true
		}
	}
	return false
}
