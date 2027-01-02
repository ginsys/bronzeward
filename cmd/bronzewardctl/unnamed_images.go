package main

import (
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// unnamedImagesRevision is the API revision that serves the machines that leave an image unnamed.
const unnamedImagesRevision = 76

// unnamedImages says under a cluster which of its machines leave a Kubernetes image to the default of
// their Talos (persistence-api.md §3.2.6). The cluster is printed already: a read that fails is said,
// and does not fail the command. moves is the epoch's count at the cluster read: an answer from another
// epoch is not about the cluster printed, and is a read that failed.
func (e *env) unnamedImages(c *client.Client, cluster string, moves int) error {
	if e.output == "json" || e.output == "yaml" || c.Revision < unnamedImagesRevision {
		return nil
	}
	var body apitypes.UnnamedImagesBody
	r, err := c.Get("/clusters/" + url.PathEscape(cluster) + "/unnamed-images")
	if err == nil {
		var all []apitypes.UnnamedImagesBody
		if all, err = decode[apitypes.UnnamedImagesBody](c, r.Body); err == nil {
			body = all[0]
		}
	}
	// An answer without its two lists of machines is no answer: it must not read as no such machine.
	whole := body.Unnamed != nil && body.Unreadable != nil
	for _, m := range body.Unnamed {
		whole = whole && m.Id != "" && len(m.Images) > 0 && !slices.Contains(m.Images, "")
	}
	for _, m := range body.Unreadable {
		whole = whole && m.Id != ""
	}
	if err == nil && !whole {
		err = errors.New("the answer holds no list of machines")
	}
	if err == nil && c.EpochMoves() != moves {
		err = errors.New("the epoch moved while the cluster was read")
	}
	if errors.As(err, new(*client.Interrupted)) {
		return err
	}
	if err != nil {
		return tf(e.out, "\nWhich machines leave a Kubernetes image unnamed could not be read: %s\n", client.Shown(err))
	}
	var t strings.Builder
	if len(body.Unnamed) > 0 {
		t.WriteString("\nMachines that leave a Kubernetes image to the default of their Talos:\n")
		// Machines with the same images share a line: a cluster can have a hundred.
		var lines []string
		machines := map[string][]string{}
		for _, m := range body.Unnamed {
			each := make([]string, len(m.Images))
			for i, image := range m.Images {
				each[i] = string(image)
			}
			images := sf("%s", strings.Join(each, ", "))
			if machines[images] == nil {
				lines = append(lines, images)
			}
			machines[images] = append(machines[images], sf("%s", machineLabel(m.Id, m.Name)))
		}
		for _, images := range lines {
			t.WriteString("  " + joined(machines[images]) + ": " + images + "\n")
		}
		t.WriteString("Before you upgrade the Talos of one of them, name the Kubernetes version for these images, publish, " +
			"and apply the release (adopt a machine that was only imported first): an upgrade otherwise changes them.\n")
	}
	if len(body.Unreadable) > 0 {
		names := make([]string, len(body.Unreadable))
		for i, m := range body.Unreadable {
			names[i] = sf("%s", machineLabel(m.Id, m.Name))
		}
		t.WriteString("\nBronzeward cannot tell which Kubernetes images the configuration of " + joined(names) + " names. " +
			"Check on each machine that its configuration names them before you upgrade its Talos.\n")
	}
	_, err = e.out.Write([]byte(t.String())) // every remote string in it went through sf
	return err
}
