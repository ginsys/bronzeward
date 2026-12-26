package talos

import (
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The two ways a Talos node names the document it refuses, as recorded on v1.14.9
// (experiments/talos-115-release/evidence/refusal-shapes.txt): the multi-error of the validation,
// and the decoder's error. The values are synthetic.

func invalid(document string) string {
	return "1 error occurred:\n\t* " + document + ": " + nodeSecret + " is not valid\n\n"
}

func undecodable(path string) string {
	return "error decoding document " + path + " (line 3): " + nodeSecret
}

// A refusal that names a document of a kind this build registers is a rejection, and says the kind
// and nothing else the node said. Every other InvalidArgument keeps the class it had.
func TestRefusedDocument(t *testing.T) {
	const mainDoc = "the main document (v1alpha1.Config)"
	named := func(kind string) string { return "the " + kind + " document" }
	cases := map[string]struct {
		msg  string
		want string // the Document of a rejection, empty for invalid-argument
	}{
		"invalid main document":        {"1 error occurred:\n\t* v1alpha1.Config: 1 error occurred:\n\t* " + nodeSecret + "\n\n", mainDoc},
		"undecodable main document":    {"error decoding document /v1alpha1/ (line 1): unknown keys found during decoding:\n" + nodeSecret, mainDoc},
		"invalid without a name":       {invalid("KubeTalosAPIAccessConfig"), named("KubeTalosAPIAccessConfig")},
		"invalid ExistingVolumeConfig": {invalid("ExistingVolumeConfig/data"), named("ExistingVolumeConfig")},
		"invalid LinkAliasConfig":      {invalid("LinkAliasConfig/net0"), named("LinkAliasConfig")},
		"invalid UserVolumeConfig":     {invalid("UserVolumeConfig/cache"), named("UserVolumeConfig")},

		// Recorded kinds that are new in Talos v1.15.0, registered by the pinned library.
		"new in v1.15.0: CPUPartitionConfig":          {undecodable("v1alpha1/CPUPartitionConfig/"), named("CPUPartitionConfig")},
		"new in v1.15.0: CPUScalingConfig":            {undecodable("v1alpha1/CPUScalingConfig/x"), named("CPUScalingConfig")},
		"new in v1.15.0: ContentLibraryConfig":        {undecodable("v1alpha1/ContentLibraryConfig/x"), named("ContentLibraryConfig")},
		"new in v1.15.0: DiskSMARTConfig":             {undecodable("v1alpha1/DiskSMARTConfig/"), named("DiskSMARTConfig")},
		"new in v1.15.0: InlineDataVolumeConfig":      {undecodable("v1alpha1/InlineDataVolumeConfig/x"), named("InlineDataVolumeConfig")},
		"new in v1.15.0: MacVLANConfig":               {undecodable("v1alpha1/MacVLANConfig/x"), named("MacVLANConfig")},
		"new in v1.15.0: NetworkLinkIngressConfig":    {undecodable("v1alpha1/NetworkLinkIngressConfig/x"), named("NetworkLinkIngressConfig")},
		"new in v1.15.0: SeccompProfileConfig":        {undecodable("v1alpha1/SeccompProfileConfig/x"), named("SeccompProfileConfig")},
		"new in v1.15.0: StaticEndpointsConfig":       {undecodable("v1alpha1/StaticEndpointsConfig/"), named("StaticEndpointsConfig")},
		"new in v1.15.0: StoragePoolConfig":           {undecodable("v1alpha1/StoragePoolConfig/x"), named("StoragePoolConfig")},
		"new in v1.15.0: VXLANConfig":                 {undecodable("v1alpha1/VXLANConfig/x"), named("VXLANConfig")},
		"new in v1.15.0: VirtualMachineConfig":        {undecodable("v1alpha1/VirtualMachineConfig/x"), named("VirtualMachineConfig")},
		"new in v1.15.0: VirtualMachineProfileConfig": {undecodable("v1alpha1/VirtualMachineProfileConfig/x"), named("VirtualMachineProfileConfig")},
		"new in v1.15.0: WorkloadResourceConfig":      {undecodable("v1alpha1/WorkloadResourceConfig/"), named("WorkloadResourceConfig")},

		"a made-up kind, invalid":     {invalid("NoSuchConfig/x"), ""},
		"a made-up kind, undecodable": {undecodable("v1alpha1/NoSuchConfig/x"), ""},
		"another API version":         {undecodable("v9/UserVolumeConfig/x"), ""},
		"a shape further on":          {"x " + invalid("UserVolumeConfig/x"), ""},
		"a decoding shape further on": {"x " + undecodable("v1alpha1/UserVolumeConfig/x"), ""},
		"two documents, the first is named": {"2 errors occurred:\n\t* UserVolumeConfig/a: bad\n\t* LinkConfig/b: bad\n\n",
			named("UserVolumeConfig")},
		"a name with a colon":            {invalid("RegistryMirrorConfig/localhost:5000"), named("RegistryMirrorConfig")},
		"a name broken by a list line":   {"1 error occurred:\n\t* UserVolumeConfig/x\n\t* LinkConfig/y: z: bad\n\n", ""},
		"an entry cut after the kind":    {"1 error occurred:\n\t* UserVolumeConfig/", ""},
		"an entry cut inside the name":   {"1 error occurred:\n\t* UserVolumeConfig/x", ""},
		"a cut entry before a list line": {"1 error occurred:\n\t* UserVolumeConfig/\n\t* LinkConfig/y: z: bad\n\n", ""},
		// The decoder writes the refused document's own apiVersion, kind and name into the path
		// unescaped, so a slash in any of them moves the kind: only the exact path names one.
		"a kind holding a slash":          {undecodable("v1alpha1/UserVolumeConfig/x/"), ""},
		"an API version holding a slash":  {undecodable("v1alpha1/UserVolumeConfig/x/Foo/y"), ""},
		"a path cut after the kind":       {"error decoding document v1alpha1/UserVolumeConfig/", ""},
		"a path without its line":         {"error decoding document v1alpha1/UserVolumeConfig/x: " + nodeSecret, ""},
		"a main path without its line":    {"error decoding document /v1alpha1/", ""},
		"a main path continued by a name": {undecodable("/v1alpha1/x/"), ""},
		// A delimiter of the path's own shape inside the supplied apiVersion, kind or name leaves two.
		"a kind holding a delimiter":         {undecodable("v1alpha1/UserVolumeConfig/x (line 3): suffix/"), ""},
		"an API version holding a delimiter": {undecodable("v1alpha1/UserVolumeConfig/x (line 1): y/Foo/z"), ""},
		"a main path holding a delimiter":    {undecodable("/v1alpha1/ (line 9): z/"), ""},
		// The validation's kind is the decoded document's, whatever its name holds.
		"a name holding the delimiter": {invalid("UserVolumeConfig/a: b"), named("UserVolumeConfig")},
		"a value shaped like a list line, after an unknown first": {
			"2 errors occurred:\n\t* NoSuchConfig/a: bad value\n\t* UserVolumeConfig/x: \n\n", ""},
		"a value shaped like a list line, after an unnamed first": {
			"2 errors occurred:\n\t* something is wrong with\n\t* UserVolumeConfig/x: \n\n", ""},
		"immediate mode": {"1 error occurred:\n\t* UserVolumeConfig/x: this config change can't be applied in immediate mode\n\n", ""},
		"immediate mode beside another document": {
			"2 errors occurred:\n\t* UserVolumeConfig/x: bad\n\t* v1alpha1.Config: not in immediate mode\n\n", ""},
	}
	// The recorded validation kinds are in the table above; these are the recorded decoding ones.
	for _, kind := range []string{"BondConfig", "ContainerConfig", "EthernetConfig", "ExternalVolumeConfig",
		"FilesystemTrimConfig", "KmsgLogConfig", "KubeCredentialProviderConfig", "KubePrismConfig", "KubeSpanConfig",
		"LinkConfig", "ResolverConfig", "SecurityProfileConfig", "UserVolumeConfig"} {
		cases["undecodable "+kind] = struct{ msg, want string }{undecodable("v1alpha1/" + kind + "/x"), named(kind)}
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := classifyApply(t.Context(), nil, status.Error(codes.InvalidArgument, c.msg))
			want := ClassRejected
			if c.want == "" {
				want = ClassInvalidArgument
			}
			// Of the response, a failure prints the class alone: its other words could be the node's.
			if strings.Contains(r.Text+r.Document, nodeSecret) {
				t.Fatal("the node's text is in the response")
			}
			if r.Class != want || r.Document != c.want {
				t.Fatalf("class %s, the document as wanted: %v; want %s, %q", r.Class, r.Document == c.want, want, c.want)
			}
			if c.want != "" && !strings.Contains(r.Text, c.want) {
				t.Fatalf("the notice does not name %q", c.want)
			}
			if len(r.Text) > 512 {
				t.Fatalf("the notice is %d bytes, over the column's 512", len(r.Text))
			}
		})
	}
}
