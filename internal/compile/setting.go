package compile

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
)

// readTypes are the types that Setting names: the reader's own words hold the text it could not
// read, so nothing else of them is passed on.
var readTypes = []string{"bool", "int", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64",
	"float64", "string", "[]string", "map[string]string", "time.Duration"}

// Setting says why a node with contract cannot decode text, a document that states one setting; ""
// where it can. The reason holds nothing of text (compilation.md §8.3).
func Setting(contract string, text []byte) (string, error) {
	decodes, ok := DecodeData[contract]
	if !ok {
		return "", &Error{Rule: RuleContract, Message: "the cluster's contract is not one this build renders"}
	}
	newValues, err := refusedValues(contract)
	if err != nil {
		return "", err
	}
	const unreadable = "Talos cannot read this value."
	places, err := undecodable(decodes, newValues, text)
	if err != nil {
		return unreadable, nil
	}
	if len(places) > 0 {
		switch p := places[0]; {
		case p.unknownKind:
			return fmt.Sprintf("Talos %s knows no document of this kind.", contract), nil
		case p.value != "":
			return fmt.Sprintf("Talos %s does not know this value; %s is the first that does.", contract, p.since), nil
		default:
			return fmt.Sprintf("Talos %s knows no setting at this path.", contract), nil
		}
	}
	if _, err := configloader.NewFromBytes(text); err != nil {
		if errors.Is(err, configloader.ErrNoConfig) {
			return unreadable, nil
		}
		// The type that the reader expected ends its line.
		line, _, _ := strings.Cut(err.Error()[strings.LastIndex(err.Error(), " into ")+1:], "\n")
		if t, ok := strings.CutPrefix(line, "into "); ok && slices.Contains(readTypes, t) {
			return "Talos reads a value of type " + t + " here.", nil
		}
		return unreadable, nil
	}
	return "", nil
}
