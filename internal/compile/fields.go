package compile

// CheckFields refuses a text that holds what a node of contract cannot decode (compilation.md §8.3):
// a document, a field or a value it does not know, a "$patch" aside (persistence-api.md §3.1.3). The
// refusal is an *Error naming the paths and nothing of the text's values.
func CheckFields(contract string, stream []byte) error {
	decodes, ok := DecodeData[contract]
	if !ok {
		return &Error{Rule: RuleContract}
	}
	values, err := refusedValues(contract)
	if err != nil {
		return err
	}
	places, err := decodePlaces(decodes, values, stream, true)
	if err != nil || len(places) == 0 {
		return err
	}
	e := &Error{Rule: RuleDecode}
	for _, p := range places {
		e.Paths = append(e.Paths, p.path.String())
	}
	return e
}
