package ingest

import "strings"

// DocumentHead is what names a document, as pairs of key and value: document is "" for the v1alpha1
// document, else Kind or Kind/name, a "/" in the kind written "~1". Talos reads no document that
// states one setting without it.
func DocumentHead(document string) []string {
	if document == "" {
		return []string{"version", "v1alpha1"}
	}
	kind, name, _ := strings.Cut(document, "/")
	head := []string{"apiVersion", "v1alpha1", "kind", strings.NewReplacer("~1", "/", "~0", "~").Replace(kind)}
	if name != "" {
		head = append(head, "name", name)
	}
	return head
}
