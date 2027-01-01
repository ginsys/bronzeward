package main

import (
	"errors"
	"net/url"
	"strings"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// unnamedImagesRevision is the API revision that serves the machines that leave an image unnamed.
const unnamedImagesRevision = 75

// unnamedImages says under a cluster which of its machines leave a Kubernetes image to the default of
// their Talos (persistence-api.md §3.2.6). The cluster is printed already: a read that fails is said,
// and does not fail the command.
func (e *env) unnamedImages(c *client.Client, cluster string) error {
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
	if errors.As(err, new(*client.Interrupted)) {
		return err
	}
	if err != nil {
		return tf(e.out, "\nWhich machines leave a Kubernetes image unnamed could not be read: %s\n", client.Shown(err))
	}
	var t strings.Builder
	if len(body.Unnamed) > 0 {
		t.WriteString("\nMachines that leave a Kubernetes image to the default of their Talos:\n")
		for _, m := range body.Unnamed {
			images := make([]string, len(m.Images))
			for i, image := range m.Images {
				images[i] = string(image)
			}
			t.WriteString(sf("  %s: %s\n", machineLabel(m.Id, m.Name), strings.Join(images, ", ")))
		}
		t.WriteString("Before you upgrade the Talos of one of them, name the Kubernetes version for these images, publish and apply it: " +
			"an upgrade otherwise changes them.\n")
	}
	if len(body.Unreadable) > 0 {
		names := make([]string, len(body.Unreadable))
		for i, m := range body.Unreadable {
			names[i] = sf("%s", machineLabel(m.Id, m.Name))
		}
		t.WriteString("\nBronzeward cannot read the configuration of " + strings.Join(names, ", ") + ".\n" +
			"Publish a new version and apply it. If a machine stays listed, check its Kubernetes images on the machine before you upgrade its Talos.\n")
	}
	_, err = e.out.Write([]byte(t.String())) // every remote string in it went through sf
	return err
}
