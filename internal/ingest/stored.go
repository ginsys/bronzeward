package ingest

import (
	"errors"

	"go.yaml.in/yaml/v3"
)

// errStored refuses a stored source that is not a well-formed sanitized source. Its text names
// no part of the source.
var errStored = errors.New("ingest: the stored source is not a well-formed sanitized source")

// Stored rebuilds a source revision's sanitized value from what persistence stored (compilation
// §6 step 1): its sanitized text, and the declarations its reference rows and embedded
// identifications hold. It checks the stream as authored, as a resume does (§3.1), and only then
// constructs the value; it cannot run the guard, which ingestion ran before the text was stored.
// A text over the size or nesting bound is a *Refusal naming the rule and a line of documents.
func Stored(documents string, decl Declarations) (Sanitized, error) {
	return rebuild(documents, decl, bounded)
}

// Rebuilt is Stored without the two bounds. Only for a text that the server made from texts that
// passed them: it can be as large as they are together. A rebuilt text that is then saved must
// pass Stored first, or no later read accepts it.
func Rebuilt(documents string, decl Declarations) (Sanitized, error) {
	return rebuild(documents, decl, func([]*yaml.Node, []Embedded) error { return nil })
}

func rebuild(documents string, decl Declarations, check func([]*yaml.Node, []Embedded) error) (Sanitized, error) {
	if documents == "" {
		return Sanitized{}, errStored
	}
	docs, err := parseStream([]byte(documents))
	if err != nil {
		return Sanitized{}, errStored
	}
	if err := check(docs, decl.Embedded); err != nil {
		return Sanitized{}, err
	}
	if err := validate(docs, decl); err != nil {
		return Sanitized{}, errStored
	}
	return newSanitized([]byte(documents), decl), nil
}
