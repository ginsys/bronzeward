package talos

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// The guards read this package's source, not its behaviour: the machinery client can apply, reset,
// reboot and upgrade a node, and the only thing between it and ingestion is that this package
// never makes such a call. Each checker has a failing control on a synthetic source, so a checker
// that silently stopped matching would fail its control rather than pass the real tree.

const (
	machineryClient = "github.com/siderolabs/talos/pkg/machinery/client"
	machineryConfig = "github.com/siderolabs/talos/pkg/machinery/resources/config"
	clientConfig    = "github.com/siderolabs/talos/pkg/machinery/client/config"
	configLoader    = "github.com/siderolabs/talos/pkg/machinery/config/configloader"
	cosiSafe        = "github.com/cosi-project/runtime/pkg/safe"
	cosiState       = "github.com/cosi-project/runtime/pkg/state"
	machineryHW     = "github.com/siderolabs/talos/pkg/machinery/resources/hardware"
	machineryCl     = "github.com/siderolabs/talos/pkg/machinery/resources/cluster"
	grpcRoot        = "google.golang.org/grpc"
	thisPackage     = "github.com/ginsys/bronzeward/internal/talos"
)

// parsePackage parses this package's non-test files.
func parsePackage(t *testing.T) map[string][]byte { return parseDir(t, ".") }

// parseDir parses the non-test files of the package in dir.
func parseDir(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, n := range names {
		if strings.HasSuffix(n, "_test.go") {
			continue
		}
		src, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		files[filepath.Base(n)] = src
	}
	if len(files) == 0 {
		t.Fatal("no source files")
	}
	return files
}

func parse(t *testing.T, name string, src []byte) *ast.File {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// exportedSurface lists a package's exported top-level names, the exported fields of its exported
// structs, every method of an exported or unexported type as "Type.Method", and the methods of its
// interfaces as "Interface.Method".
func exportedSurface(t *testing.T, files map[string][]byte) []string {
	t.Helper()
	var out []string
	for name, src := range files {
		f := parse(t, name, src)
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil {
					if d.Name.IsExported() {
						out = append(out, d.Name.Name)
					}
					continue
				}
				typ := d.Recv.List[0].Type
				if s, ok := typ.(*ast.StarExpr); ok {
					typ = s.X
				}
				out = append(out, typ.(*ast.Ident).Name+"."+d.Name.Name)
			case *ast.GenDecl:
				for _, s := range d.Specs {
					switch s := s.(type) {
					case *ast.TypeSpec:
						if s.Name.IsExported() {
							out = append(out, s.Name.Name)
						}
						switch ty := s.Type.(type) {
						case *ast.StructType:
							for _, fl := range ty.Fields.List {
								for _, n := range fl.Names {
									if n.IsExported() {
										out = append(out, s.Name.Name+"."+n.Name)
									}
								}
								if len(fl.Names) == 0 {
									out = append(out, s.Name.Name+".<embedded>")
								}
							}
						case *ast.InterfaceType:
							for _, m := range ty.Methods.List {
								for _, n := range m.Names {
									out = append(out, s.Name.Name+"."+n.Name)
								}
								if len(m.Names) == 0 {
									out = append(out, s.Name.Name+".<embedded>")
								}
							}
						}
					case *ast.ValueSpec:
						for _, n := range s.Names {
							if n.IsExported() {
								out = append(out, n.Name)
							}
						}
					}
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

var surface = []string{
	"Applier", "Applier.ApplyNoReboot", "Applier.Close", "Bound", "BoundApplier", "Class", "ClassAccepted", "ClassCode",
	"ClassInvalidArgument", "ClassRejected", "ClassTransport", "ClassUnrecognised",
	"Config", "Config.Bytes", "Config.Digest", "Config.Format", "Config.GoString", "Config.MarshalJSON",
	"Config.MarshalText", "Config.MarshalYAML", "Config.ResourceVersion", "Config.String",
	"ConfigurationDigest", "Dial", "DialApplier", "DialOption", "ErrNoDeadline", "ErrUndecodable", "Identity",
	"Identity.ClusterID", "Identity.NodeID", "Identity.SMBIOSUUID",
	"ParseEndpoint",
	"Reader", "Reader.Close", "Reader.Identity", "Reader.MachineConfig", "Reader.Version",
	"Response", "Response.Accounts", "Response.Class", "Response.Code", "Response.Document", "Response.Text", "ServerName", "TransportFailure",
	"applier.ApplyNoReboot", "applier.Close",
	"bound.Close", "bound.ctx", "bound.shut", "boundApplier.<embedded>", "boundApplier.ApplyNoReboot",
	"boundReader.<embedded>", "boundReader.Identity", "boundReader.MachineConfig", "boundReader.Version",
	"reader.Close", "reader.Identity", "reader.MachineConfig", "reader.Version",
	"requestError.Error", "requestError.GRPCStatus", "requestError.Is", "requestError.Unwrap",
}

func TestExportedSurface(t *testing.T) {
	if got := exportedSurface(t, parsePackage(t)); !slices.Equal(got, surface) {
		t.Fatalf("surface\n got %q\nwant %q", got, surface)
	}
	// Control: one more method on the concrete type is a different surface.
	control := map[string][]byte{"x.go": []byte("package talos\ntype reader struct{}\nfunc (r *reader) Apply() {}\n")}
	if got := exportedSurface(t, control); slices.Contains(got, "reader.Apply") == false || slices.Equal(got, surface) {
		t.Fatalf("control not flagged: %q", got)
	}
	t.Logf("control: a source with reader.Apply has surface %q, not the allowlist", exportedSurface(t, control))
}

// denied are the machinery client's sub-clients and mutating calls, and COSI's writers. The
// allowlists below are the guard; this list catches the names in any other position too (a
// method value, a type, a string-free reference through another identifier).
var denied = []string{
	"MachineClient", "ClusterClient", "StorageClient", "TimeClient", "InspectClient", "ImageClient",
	"DebugClient", "LifecycleClient", "Inspect",
	"ContentLibraryClient", "HypervisorClient", "MachineStorageClient", "StoragePoolClient",
	"ApplyConfiguration", "Bootstrap", "BlockDeviceWipe", "GenerateClientConfiguration",
	"ImagePull", "MetaDelete", "MetaWrite", "PacketCapture",
	"Reboot", "Reset", "ResetGeneric", "Restart", "Rollback", "ServiceRestart", "ServiceStart",
	"ServiceStop", "Shutdown", "Upgrade", "UpgradeWithOptions",
	"EtcdAlarmDisarm", "EtcdDefragment", "EtcdForfeitLeadership", "EtcdLeaveCluster", "EtcdRecover",
	"EtcdRemoveMemberByID",
	"Create", "Update", "Destroy", "Modify", "StateModify", "StateModifyWithResult", "Teardown",
	"AddFinalizer", "RemoveFinalizer",
}

// allowedSelectors are, per imported package, the only names this package may use from it. The
// client is built from a talosconfig's bytes and one endpoint: no option that reads a file
// (WithConfigFromFile, WithDefaultConfig) or sends node metadata (WithNode, WithNodes) is listed
// (persistence-api §3.3).
var allowedSelectors = map[string][]string{
	machineryClient: {"Client", "New", "OptionFunc", "WithConfigContext", "WithEndpoints", "WithGRPCDialOptions"},
	grpcRoot:        {"WithAuthority"},
	machineryConfig: {"ActiveID", "MachineConfig"},
	clientConfig:    {"Context", "FromBytes"},
	// The decoder alone, on bytes this package writes itself: refusal.go asks it which document
	// kinds the build registers. It parses; nothing of it reaches a node.
	configLoader: {"NewFromBytes", "WithNoValidation"},
	cosiSafe:     {"StateGetByID"},
	cosiState:    {"IsNotFoundError"},
	machineryHW:  {"SystemInformation", "SystemInformationID"},
	machineryCl:  {"Identity", "Info", "InfoID", "LocalIdentity"},
}

// clientMembers are the only members of the stored client (the `api` field) this package uses.
var clientMembers = []string{"COSI", "Close", "Version"}

// policy is what one source file may use of the machinery: per imported package the selectors, of
// the stored client (the `api` field of holder) the members, and which denied names it is exempt
// from. Reader's file has readerPolicy; the one file that sends a request has applierPolicy, and no
// other file may use ApplyConfiguration (the denied list still names it there).
type policy struct {
	selectors map[string][]string
	members   []string
	holder    string
	exempt    []string
	// readers are the safe functions the COSI client may be passed to.
	readers []string
	// dialOption is the one gRPC dial option the file may pass, as the only argument of
	// client.WithGRPCDialOptions. Where dialer is set, its argument is a call of that function with
	// no arguments, so no other dialer, which could move the dial target, takes its place.
	dialOption, dialer string
	// lends is whether the file may lend the stored client to readIdentity, as its second argument
	// and nowhere else; declares is whether it may declare readIdentity, whose second parameter has
	// the client's type. readIdentityViolations pins what that function does with it.
	lends, declares bool
}

// lender is the one function the stored client may be passed to.
const lender = "readIdentity"

var readerPolicy = policy{selectors: allowedSelectors, members: clientMembers, holder: "reader", readers: []string{"StateGetByID"},
	dialOption: "WithAuthority", lends: true, declares: true}

const (
	machineryMachine = "github.com/siderolabs/talos/pkg/machinery/api/machine"
	machineryRuntime = "github.com/siderolabs/talos/pkg/machinery/resources/runtime"
	machineryK8s     = "github.com/siderolabs/talos/pkg/machinery/resources/k8s"
	applyFile        = "apply.go"
	discoverDir      = "discover"
	discoverPackage  = thisPackage + "/" + discoverDir
)

// discoverPolicy is internal/talos/discover's, the package the CLI links (decision T2's one
// exception). The client is constructed and held as Reader's is, and the package may list COSI
// resources, which Reader may not: of the cluster package it may also name Member, and of the
// runtime package PlatformMetadata, the platform's name. Nothing else of either package, no
// request that changes a node, and no node routing metadata.
var discoverPolicy = policy{
	selectors: map[string][]string{
		machineryClient:  {"Client", "New", "OptionFunc", "WithConfigContext", "WithEndpoints", "WithGRPCDialOptions"},
		grpcRoot:         {"WithAuthority"},
		clientConfig:     {"Config", "Context", "FromBytes"},
		cosiSafe:         {"StateGetByID", "StateListAll"},
		cosiState:        {"IsNotFoundError"},
		machineryHW:      {"SystemInformation", "SystemInformationID"},
		machineryCl:      {"Identity", "Info", "InfoID", "LocalIdentity", "Member"},
		machineryK8s:     {"KubePrismEndpoint", "KubePrismEndpoints", "KubePrismEndpointsID"},
		machineryRuntime: {"PlatformMetadata", "PlatformMetadataID"},
	},
	members:    clientMembers,
	holder:     "node",
	readers:    []string{"StateGetByID", "StateListAll"},
	dialOption: "WithAuthority",
}

// applierMembers are the only members of the Applier's stored client.
var applierMembers = []string{"ApplyConfiguration", "Close"}

// applierPolicy is apply.go's: the client constructed as Reader's is, with the one dialer that
// dials once (dialOnce), the one request type with its no-reboot mode constant, the one call, and the
// client lent to readIdentity, which reads the identity on the connection the call then uses. It
// holds no COSI member and no resource type, so no read of its own. applierShapeViolations holds
// the request to its shape.
var applierPolicy = policy{
	selectors: map[string][]string{
		machineryClient:  {"Client", "New", "NodeError", "WithConfigContext", "WithEndpoints", "WithGRPCDialOptions"},
		grpcRoot:         {"MaxRetryRPCBufferSize", "WithContextDialer"}, // the one call option of the apply, the one dial option
		machineryMachine: {"ApplyConfigurationRequest", "ApplyConfigurationRequest_NO_REBOOT", "ApplyConfigurationResponse"},
	},
	members:    applierMembers,
	holder:     "applier",
	exempt:     []string{"ApplyConfiguration"},
	dialOption: "WithContextDialer",
	dialer:     "dialOnce",
	lends:      true,
}

// machineryViolations reports every use of the machinery client outside the reader allowlist in one
// source file.
func machineryViolations(t *testing.T, name string, src []byte) []string {
	t.Helper()
	return policyViolations(t, name, src, readerPolicy)
}

// policyViolations reports every use of the machinery client outside pol in one source file.
func policyViolations(t *testing.T, name string, src []byte, pol policy) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, 0) // object resolution: idents bound from client.New
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	flag := func(n ast.Node, format string, args ...any) {
		out = append(out, fset.Position(n.Pos()).String()+": "+fmt.Sprintf(format, args...))
	}
	local := map[string]string{} // local package name → import path, for the machinery imports
	for _, im := range f.Imports {
		p, _ := strconv.Unquote(im.Path.Value)
		// gRPC's root package is held because client.WithGRPCDialOptions takes any dial option, a
		// custom dialer included, which would move the dial target; its subpackages (codes, status,
		// metadata) carry no option and stay free.
		if p != grpcRoot && !strings.HasPrefix(p, "github.com/siderolabs/") && !strings.HasPrefix(p, "github.com/cosi-project/") {
			continue
		}
		if _, ok := pol.selectors[p]; !ok {
			flag(im, "import %s is not allowlisted", p)
			continue
		}
		n := filepath.Base(p)
		if im.Name != nil {
			n = im.Name.Name
		}
		if n == "_" || n == "." {
			flag(im, "import %s as %s", p, n)
			continue
		}
		local[n] = p
	}

	// The parser leaves a receiver type parameter's name unresolved (Obj == nil), as it does an
	// import's, so isPkgSel would take grpc.WithAuthority in `func (_ box[grpc]) …` for the package.
	ast.Inspect(f, func(n ast.Node) bool {
		d, ok := n.(*ast.FuncDecl)
		if !ok || d.Recv == nil || len(d.Recv.List) == 0 {
			return true
		}
		recv := ast.Unparen(d.Recv.List[0].Type)
		if s, ok := recv.(*ast.StarExpr); ok {
			recv = ast.Unparen(s.X)
		}
		var params []ast.Expr
		switch v := recv.(type) {
		case *ast.IndexExpr:
			params = []ast.Expr{v.Index}
		case *ast.IndexListExpr:
			params = v.Indices
		}
		for _, e := range params {
			if id, ok := e.(*ast.Ident); ok && local[id.Name] != "" {
				flag(id, "receiver type parameter %s has the name of an imported package", id.Name)
			}
		}
		return true
	})

	parents := map[ast.Node]ast.Node{}
	var stack []ast.Node
	ast.Inspect(f, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		if len(stack) > 0 {
			parents[n] = stack[len(stack)-1]
		}
		stack = append(stack, n)
		return true
	})

	// Identifiers bound from client.New's result. client.New appears only as the one call of an
	// assignment to a plain variable, whose every use the next walk checks: an alias of the
	// constructor, a var declaration, or a call returned or passed on would hand the client out
	// unchecked.
	bound := map[*ast.Object]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		s, ok := n.(*ast.SelectorExpr)
		if !ok || !isPkgSel(s, local, machineryClient, "New") {
			return true
		}
		call, _ := parents[s].(*ast.CallExpr)
		a, _ := parents[call].(*ast.AssignStmt)
		if call == nil || call.Fun != s || a == nil || len(a.Rhs) != 1 {
			flag(s, "client.New is used other than as `c, err := client.New(…)`")
			return true
		}
		if id, ok := a.Lhs[0].(*ast.Ident); ok && id.Obj != nil {
			bound[id.Obj] = true
		} else {
			flag(a, "client.New's result is not bound to a plain variable")
		}
		return true
	})

	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			if slices.Contains(denied, n.Name) && !slices.Contains(pol.exempt, n.Name) {
				flag(n, "%s is denied", n.Name)
			}
			if n.Obj != nil && bound[n.Obj] {
				if _, isDef := parents[n].(*ast.AssignStmt); isDef && isLHS(parents[n].(*ast.AssignStmt), n) {
					break
				}
				switch p := parents[n].(type) {
				case *ast.SelectorExpr:
					if p.X == n && slices.Contains(pol.members, p.Sel.Name) && p.Sel.Name != "COSI" {
						break
					}
					flag(n, "the client from client.New is used as %s.%s", n.Name, p.Sel.Name)
				case *ast.KeyValueExpr:
					lit, _ := parents[p].(*ast.CompositeLit)
					if k, ok := p.Key.(*ast.Ident); ok && k.Name == "api" && p.Value == n && lit != nil && isIdent(lit.Type, pol.holder) {
						break
					}
					flag(n, "the client from client.New is stored other than in %s's api field", pol.holder)
				default:
					flag(n, "the client from client.New escapes (%T)", p)
				}
			}
		case *ast.SelectorExpr:
			if x, ok := n.X.(*ast.Ident); ok {
				if p, ok := local[x.Name]; ok {
					if !slices.Contains(pol.selectors[p], n.Sel.Name) {
						flag(n, "%s.%s is not allowlisted", x.Name, n.Sel.Name)
					}
					break
				}
			}
			if n.Sel.Name == "api" && !(pol.lends && isLent(n, parents)) {
				outer, ok := parents[n].(*ast.SelectorExpr)
				if !ok || outer.X != n {
					flag(n, "the api field is used bare")
					break
				}
				if !slices.Contains(pol.members, outer.Sel.Name) {
					flag(outer, "api.%s is not allowlisted", outer.Sel.Name)
				}
			}
			if n.Sel.Name == "COSI" {
				call, ok := parents[n].(*ast.CallExpr)
				if !ok || !slices.Contains(call.Args, ast.Expr(n)) || !isSafeRead(call.Fun, local, pol.readers) {
					flag(n, "COSI is used other than as an argument to safe.StateGetByID")
				}
			}
		}
		return true
	})

	// A file has one gRPC dial option (the server name for a reader, the dial-once dialer for the
	// applier), and only as the sole argument of client.WithGRPCDialOptions: that call takes any
	// option, so an argument that is not a plain grpc.<option>(x) (another option, a helper's result,
	// a spread slice, a second option beside it) is flagged, and so is the option anywhere else.
	want := "grpc." + pol.dialOption + "(x)"
	if pol.dialer != "" {
		want = "grpc." + pol.dialOption + "(" + pol.dialer + "())"
	}
	ast.Inspect(f, func(n ast.Node) bool {
		s, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if isPkgSel(s, local, grpcRoot, pol.dialOption) {
			call, _ := parents[s].(*ast.CallExpr)
			outer, _ := parents[call].(*ast.CallExpr)
			if call == nil || call.Fun != s || outer == nil || !isPkgSel(outer.Fun, local, machineryClient, "WithGRPCDialOptions") {
				flag(s, "grpc.%s is used other than as an argument of client.WithGRPCDialOptions", pol.dialOption)
			}
			return true
		}
		if !isPkgSel(s, local, machineryClient, "WithGRPCDialOptions") {
			return true
		}
		bad := func() { flag(s, "client.WithGRPCDialOptions is not called with exactly one %s", want) }
		call, _ := parents[s].(*ast.CallExpr)
		if call == nil || call.Fun != s || call.Ellipsis.IsValid() || len(call.Args) != 1 {
			bad()
			return true
		}
		arg, ok := call.Args[0].(*ast.CallExpr)
		if !ok || !isPkgSel(arg.Fun, local, grpcRoot, pol.dialOption) || len(arg.Args) != 1 {
			bad()
			return true
		}
		if pol.dialer != "" {
			d, ok := arg.Args[0].(*ast.CallExpr)
			if !ok || len(d.Args) != 0 || !isFunc(d.Fun, pol.dialer) {
				bad()
			}
		}
		return true
	})

	// The client type appears only as reader's api field, and as readIdentity's client parameter.
	ast.Inspect(f, func(n ast.Node) bool {
		s, ok := n.(*ast.SelectorExpr)
		if !ok || !isPkgSel(s, local, machineryClient, "Client") {
			return true
		}
		star, ok := parents[s].(*ast.StarExpr)
		field, ok2 := parents[star].(*ast.Field)
		if ok && ok2 && pol.declares && isLenderParam(field, parents) {
			return true
		}
		if !ok || !ok2 || len(field.Names) != 1 || field.Names[0].Name != "api" {
			flag(s, "client.Client used other than as the api field's type")
		}
		return true
	})
	return out
}

// isFunc reports whether e names the package function called name: an identifier the file does not
// bind (declared in another file) or binds to a function declaration, never a local variable or a
// parameter of the same spelling.
func isFunc(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name && (id.Obj == nil || id.Obj.Kind == ast.Fun)
}

// isLent reports whether s, a use of an api field, is the second argument of a call of lender.
func isLent(s *ast.SelectorExpr, parents map[ast.Node]ast.Node) bool {
	call, ok := parents[s].(*ast.CallExpr)
	return ok && isFunc(call.Fun, lender) && len(call.Args) == 2 && call.Args[1] == ast.Expr(s)
}

// isLenderParam reports whether field is the second parameter of the function lender.
func isLenderParam(field *ast.Field, parents map[ast.Node]ast.Node) bool {
	list, ok := parents[field].(*ast.FieldList)
	if !ok {
		return false
	}
	typ, ok := parents[list].(*ast.FuncType)
	if !ok || typ.Params != list || len(list.List) != 2 || list.List[1] != field || len(field.Names) != 1 {
		return false
	}
	d, ok := parents[typ].(*ast.FuncDecl)
	return ok && d.Recv == nil && d.Name.Name == lender
}

// lenderReads are the reads lender may make, in order: the identity check's three resources.
var lenderReads = []string{
	"safe.StateGetByID[*hardware.SystemInformation](direct(ctx), c.COSI, hardware.SystemInformationID)",
	"safe.StateGetByID[*cluster.Identity](direct(ctx), c.COSI, cluster.LocalIdentity)",
	"safe.StateGetByID[*cluster.Info](direct(ctx), c.COSI, cluster.InfoID)",
}

// lenderCalls are the other calls lender's body may make. None is given the client: every use of the
// client parameter is one of lenderReads.
var lenderCalls = []string{"direct", "state.IsNotFoundError", "newRequestError", "clusterid.Canonical",
	"si.TypedSpec", "ni.TypedSpec", "ci.TypedSpec"}

// readIdentityViolations pins the one function the sending client is lent to. In the package's
// sources there is exactly one declaration of it, in talos.go, as
// func readIdentity(ctx context.Context, c *client.Client); its body makes exactly lenderReads, uses
// the client in no other way, makes no call outside lenderCalls, starts no goroutine or deferred
// call, and holds nothing that could run a read twice (repeatable). So an Applier that lends its
// client lends the identity read alone, each of its reads once.
func readIdentityViolations(t *testing.T, srcs map[string][]byte) []string {
	t.Helper()
	fset := token.NewFileSet()
	var out []string
	found := 0
	for name, src := range srcs {
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			d, ok := decl.(*ast.FuncDecl)
			if !ok || d.Recv != nil || d.Name.Name != lender {
				continue
			}
			found++
			flag := func(n ast.Node, format string, args ...any) {
				out = append(out, fset.Position(n.Pos()).String()+": "+fmt.Sprintf(format, args...))
			}
			if name != "talos.go" {
				flag(d, "%s is declared outside talos.go", lender)
			}
			var params []string
			for _, p := range d.Type.Params.List {
				for _, id := range p.Names {
					params = append(params, id.Name+" "+types.ExprString(p.Type))
				}
			}
			if !slices.Equal(params, []string{"ctx context.Context", "c *client.Client"}) {
				flag(d, "parameters %q, want ctx context.Context and c *client.Client", params)
			}
			var reads []string
			allowed := map[*ast.Ident]bool{} // the client's uses inside an allowed read
			ast.Inspect(d.Body, func(n ast.Node) bool {
				if repeatable(n) {
					flag(n, "a loop, label, goto or function literal, which could run a read twice")
				}
				switch n := n.(type) {
				case *ast.GoStmt, *ast.DeferStmt:
					flag(n, "a goroutine or deferred call")
				case *ast.CallExpr:
					text := types.ExprString(n)
					if slices.Contains(lenderReads, text) {
						reads = append(reads, text)
						ast.Inspect(n, func(m ast.Node) bool {
							if id, ok := m.(*ast.Ident); ok && id.Name == "c" {
								allowed[id] = true
							}
							return true
						})
						return true
					}
					if fun := types.ExprString(n.Fun); !slices.Contains(lenderCalls, fun) {
						flag(n, "the call of %s is not one of the identity read's", fun)
					}
				case *ast.Ident:
					if n.Name == "c" && !allowed[n] {
						flag(n, "the client is used other than in one of the three identity reads")
					}
				}
				return true
			})
			if !slices.Equal(reads, lenderReads) {
				flag(d, "the reads are %q, want exactly %q", reads, lenderReads)
			}
		}
	}
	if found != 1 {
		out = append(out, fmt.Sprintf("%d declarations of %s; want exactly one", found, lender))
	}
	return out
}

// The pin on readIdentity holds the package, and each control is a change it must report.
func TestReadIdentityPinned(t *testing.T) {
	srcs := parsePackage(t)
	if got := readIdentityViolations(t, srcs); len(got) != 0 {
		t.Fatalf("readIdentity: %q", got)
	}
	real := string(srcs["talos.go"])
	const anchor = "	id.NodeID, id.ClusterID = ni.TypedSpec().NodeID, ci.TypedSpec().ClusterID\n"
	if strings.Count(real, anchor) != 1 {
		t.Fatalf("control: talos.go holds the anchor %d times, want once", strings.Count(real, anchor))
	}
	add := func(line string) string { return strings.Replace(real, anchor, "\t"+line+"\n"+anchor, 1) }
	for name, c := range map[string]struct{ src, want string }{
		"a fourth read": {add("_, _ = safe.StateGetByID[*cluster.Info](direct(ctx), c.COSI, cluster.InfoID)"), "the reads are"},
		"a machine configuration read": {add("_, _ = safe.StateGetByID[*cfgres.MachineConfig](direct(ctx), c.COSI, cfgres.ActiveID)"),
			"the client is used other than"},
		"a mutating call":      {add("_, _ = c.ApplyConfiguration(ctx, nil)"), "the call of c.ApplyConfiguration"},
		"the client passed on": {add("keep(c)"), "the call of keep"},
		"the client kept":      {add("other = c"), "the client is used other than"},
		"a function literal":   {add("_ = func() {}"), "could run a read twice"},
		"a loop":               {add("for range 2 {\n}"), "could run a read twice"},
		"a read retried by goto": {strings.Replace(add("if err != nil {\n\t\tgoto retry\n\t}"), "\tsi, err := safe.StateGetByID", "retry:\n\tsi, err := safe.StateGetByID", 1),
			"could run a read twice"},
		"a deferred call":         {add("defer direct(ctx)"), "a goroutine or deferred call"},
		"a read through a reader": {add("_, _ = (&reader{api: c}).MachineConfig(ctx)"), "the call of"},
		"a read left out":         {strings.Replace(real, "safe.StateGetByID[*cluster.Info](direct(ctx), c.COSI, cluster.InfoID)", "other()", 1), "the reads are"},
		"no declaration":          {"package talos\n", "0 declarations"},
	} {
		changed := map[string][]byte{"talos.go": []byte(c.src)}
		if got := strings.Join(readIdentityViolations(t, changed), "\n"); !strings.Contains(got, c.want) {
			t.Errorf("control %s: no violation %q in:\n%s", name, c.want, got)
		}
	}
	moved := map[string][]byte{"apply.go": []byte(real)}
	if got := strings.Join(readIdentityViolations(t, moved), "\n"); !strings.Contains(got, "declared outside talos.go") {
		t.Errorf("control: a declaration in apply.go is not flagged: %q", got)
	}
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

func isLHS(a *ast.AssignStmt, id *ast.Ident) bool {
	return slices.ContainsFunc(a.Lhs, func(e ast.Expr) bool { return e == id })
}

func isPkgSel(e ast.Expr, local map[string]string, path, name string) bool {
	s, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	x, ok := s.X.(*ast.Ident)
	// x.Obj is nil for an imported package name and set for a local binding of the same spelling, which
	// would otherwise pass for the package (a parse without object resolution leaves every Obj nil).
	return ok && x.Obj == nil && local[x.Name] == path && s.Sel.Name == name
}

// isSafeRead reports whether fun is one of the named functions of COSI's safe package, with or
// without type arguments.
func isSafeRead(fun ast.Expr, local map[string]string, names []string) bool {
	switch f := fun.(type) {
	case *ast.IndexExpr:
		fun = f.X
	case *ast.IndexListExpr:
		fun = f.X
	}
	return slices.ContainsFunc(names, func(n string) bool { return isPkgSel(fun, local, cosiSafe, n) })
}

// The type-checked guards follow a method to its declaration, whatever spelling reaches it: an
// aliased constructor or type, an embedding, a helper in another file, a value returned by another
// package. They read type information from export data: `go list -export -deps -test` compiles
// the module and its dependencies, as `go test` does, and names each package's export file. A value
// converted to an interface and asserted elsewhere is dynamic dispatch, which no static check
// follows; the syntactic checks above, and Config's refusal to render, stay the guard there.

type listedPackage struct {
	ImportPath, Dir, Export, ForTest   string
	GoFiles, TestGoFiles, XTestGoFiles []string
}

var listed struct {
	once sync.Once
	pkgs []listedPackage
	err  error
}

// goList lists the source roots' packages and every dependency, with export data.
func goList(t *testing.T) []listedPackage {
	t.Helper()
	root := moduleRoot(t)
	listed.once.Do(func() {
		args := []string{"list", "-export", "-deps", "-test", "-json"}
		for _, r := range sourceRoots {
			args = append(args, "./"+r+"/...")
		}
		cmd := exec.Command("go", args...)
		cmd.Dir = root
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			listed.err = fmt.Errorf("go list: %v\n%s", err, stderr.Bytes())
			return
		}
		for dec := json.NewDecoder(bytes.NewReader(out)); dec.More(); {
			var p listedPackage
			if listed.err = dec.Decode(&p); listed.err != nil {
				return
			}
			listed.pkgs = append(listed.pkgs, p)
		}
	})
	if listed.err != nil {
		t.Fatal(listed.err)
	}
	return listed.pkgs
}

// listedExports maps each listed entry's import path to its export file.
func listedExports(t *testing.T) map[string]string {
	t.Helper()
	exports := map[string]string{}
	for _, p := range goList(t) {
		exports[p.ImportPath] = p.Export
	}
	return exports
}

// typeCheck checks one package's source, reading its imports from the export files named in
// exports; under maps an import path to another entry (an external test imports the package as
// compiled for its tests), and given supplies packages checked from synthetic source.
func typeCheck(t *testing.T, fset *token.FileSet, path string, files []*ast.File, exports, under map[string]string, given map[string]*types.Package) (*types.Package, *types.Info) {
	t.Helper()
	gc := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		if v, ok := under[path]; ok {
			path = v
		}
		if exports[path] == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(exports[path])
	})
	conf := types.Config{Importer: importerFunc(func(path string) (*types.Package, error) {
		if p, ok := given[path]; ok {
			return p, nil
		}
		return gc.Import(path)
	})}
	info := &types.Info{
		Selections: map[*ast.SelectorExpr]*types.Selection{},
		Uses:       map[*ast.Ident]types.Object{},
	}
	pkg, err := conf.Check(path, fset, files, info)
	if err != nil {
		t.Fatalf("type-checking %s: %v", path, err)
	}
	return pkg, info
}

type importerFunc func(string) (*types.Package, error)

func (f importerFunc) Import(path string) (*types.Package, error) { return f(path) }

func parseSources(t *testing.T, fset *token.FileSet, srcs map[string][]byte) []*ast.File {
	t.Helper()
	var files []*ast.File
	for name, src := range srcs {
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	return files
}

// memberAllowlist are, per package, the only fields and methods of its types this package may
// select: of the machinery client, those of clientMembers; of COSI's state, none (COSI only
// reaches safe.StateGetByID).
var memberAllowlist = map[string][]string{
	machineryClient: clientMembers,
	"github.com/cosi-project/runtime/pkg/state": nil,
}

// typedMachineryViolations reports every selection of a machinery client or COSI state member
// outside memberAllowlist, by the member's declaration.
func typedMachineryViolations(t *testing.T, srcs map[string][]byte) []string {
	return typedViolationsIn(t, srcs, thisPackage)
}

// typedViolationsIn is typedMachineryViolations for the package at path.
func typedViolationsIn(t *testing.T, srcs map[string][]byte, path string) []string {
	t.Helper()
	fset := token.NewFileSet()
	_, info := typeCheck(t, fset, path, parseSources(t, fset, srcs), listedExports(t), nil, nil)
	var out []string
	for sel, s := range info.Selections {
		obj := s.Obj()
		if obj.Pkg() == nil {
			continue
		}
		allowed, ok := memberAllowlist[obj.Pkg().Path()]
		if ok && obj.Pkg().Path() == machineryClient && filepath.Base(fset.Position(sel.Pos()).Filename) == applyFile {
			allowed = applierMembers
		}
		if ok && !slices.Contains(allowed, obj.Name()) {
			out = append(out, fmt.Sprintf("%s: %s member %s is not allowlisted", fset.Position(sel.Sel.Pos()), obj.Pkg().Path(), obj.Name()))
		}
	}
	slices.Sort(out)
	return out
}

// applierShapeViolations holds the one file that sends a request to its shape: exactly one
// ApplyConfiguration call, exactly one request literal, whose only keys are Data and Mode, the mode
// being the no-reboot constant, and the call's one option `grpc.MaxRetryRPCBufferSize(0)`, which
// commits the attempt when the request is sent so grpc-go cannot replay it (it re-sends a first
// attempt whose stream was reset with REFUSED_STREAM, and the dial option that disables retry does
// not stop that). The policy check bounds what the file may name; this bounds what it may send
// with it (a dry run, a try-mode timeout and another mode are all fields or constants of the
// allowed request type). It also holds the lending of the client: the file's text has exactly one
// call of lender, assigned by a statement of the sending function's body that ends before the send
// (readThenSend), and that function holds no loop, label, goto or function literal. This is a check
// of the text's shape and does not follow execution: a function that calls itself, for one, is not
// seen, so the number of identity reads per send is not held here. That no send goes unchecked is
// held by the behaviour tests of the applier and the dispatch sender, which attempt sends to
// refused, unreadable and moved nodes and assert that no apply reaches them.
func applierShapeViolations(t *testing.T, name string, src []byte) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	flag := func(n ast.Node, format string, args ...any) {
		out = append(out, fset.Position(n.Pos()).String()+": "+fmt.Sprintf(format, args...))
	}
	isSel := func(e ast.Expr, pkg, sel string) bool {
		s, ok := e.(*ast.SelectorExpr)
		if !ok || s.Sel.Name != sel {
			return false
		}
		x, ok := s.X.(*ast.Ident)
		return ok && x.Name == pkg
	}
	// inline is the request literal of a call's second argument: `&machine.ApplyConfigurationRequest{…}`
	// written in the call, so no variable holds the request between its construction and the send.
	inline := func(e ast.Expr) bool {
		u, ok := e.(*ast.UnaryExpr)
		if !ok || u.Op != token.AND {
			return false
		}
		lit, ok := u.X.(*ast.CompositeLit)
		return ok && isSel(lit.Type, "machine", "ApplyConfigurationRequest")
	}
	// noReplay is the call option `grpc.MaxRetryRPCBufferSize(0)`: any other size leaves the request
	// in the replay buffer, where a refused stream is sent again.
	noReplay := func(e ast.Expr) bool {
		c, ok := e.(*ast.CallExpr)
		if !ok || !isSel(c.Fun, "grpc", "MaxRetryRPCBufferSize") || len(c.Args) != 1 {
			return false
		}
		lit, ok := c.Args[0].(*ast.BasicLit)
		return ok && lit.Kind == token.INT && lit.Value == "0"
	}
	selections, calls, literals := 0, 0, 0
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if n.Sel.Name == "ApplyConfiguration" {
				selections++
			}
		case *ast.CallExpr:
			// The one send: the member called directly on the stored client (`a.api.ApplyConfiguration`),
			// never a method value that is called later or twice, with the request built in the call.
			s, ok := n.Fun.(*ast.SelectorExpr)
			if !ok || s.Sel.Name != "ApplyConfiguration" {
				return true
			}
			if x, ok := s.X.(*ast.SelectorExpr); !ok || x.Sel.Name != "api" || len(n.Args) != 3 || !inline(n.Args[1]) || !noReplay(n.Args[2]) {
				flag(n, "ApplyConfiguration is called other than as `x.api.ApplyConfiguration(ctx, &machine.ApplyConfigurationRequest{…}, grpc.MaxRetryRPCBufferSize(0))`")
				return true
			}
			calls++
		case *ast.CompositeLit:
			if !isSel(n.Type, "machine", "ApplyConfigurationRequest") {
				return true
			}
			literals++
			keys := map[string]bool{}
			for _, e := range n.Elts {
				kv, ok := e.(*ast.KeyValueExpr)
				k, isIdent := ast.Expr(nil), false
				if ok {
					k, isIdent = kv.Key, true
				}
				id, ok2 := k.(*ast.Ident)
				if !isIdent || !ok2 || (id.Name != "Data" && id.Name != "Mode") {
					flag(e, "the request sets a field other than Data and Mode")
					continue
				}
				keys[id.Name] = true
				if id.Name == "Mode" && !isSel(kv.Value, "machine", "ApplyConfigurationRequest_NO_REBOOT") {
					flag(e, "the request's mode is not machine.ApplyConfigurationRequest_NO_REBOOT")
				}
			}
			if !keys["Data"] || !keys["Mode"] {
				flag(n, "the request does not set both Data and Mode")
			}
		}
		return true
	})
	if selections != 1 || calls != 1 {
		out = append(out, fmt.Sprintf("%s: %d ApplyConfiguration selections and %d direct calls with an inline request; want exactly one of each", name, selections, calls))
	}
	if literals != 1 {
		out = append(out, fmt.Sprintf("%s: %d request literals; want exactly one", name, literals))
	}
	reads, ordered := 0, false
	for _, decl := range f.Decls {
		var lent []*ast.CallExpr
		var sends []token.Pos
		var repeats []ast.Node
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				if n.Sel.Name == "ApplyConfiguration" {
					sends = append(sends, n.Pos())
				}
			case *ast.CallExpr:
				if id, ok := n.Fun.(*ast.Ident); ok && id.Name == lender {
					lent = append(lent, n)
				}
			}
			if repeatable(n) {
				repeats = append(repeats, n)
			}
			return true
		})
		reads += len(lent)
		if len(lent) != 1 || len(sends) == 0 {
			continue
		}
		for _, n := range repeats {
			flag(n, "the function that sends holds something that could run the identity read twice")
		}
		ordered = ordered || readThenSend(decl, lent[0], sends[0])
	}
	if reads != 1 || !ordered {
		out = append(out, fmt.Sprintf("%s: %d calls of %s; want exactly one, assigned by a statement of the sending function's body before the send",
			name, reads, lender))
	}
	return out
}

// readThenSend reports whether read runs, and has returned, on every path that reaches the send:
// it is the whole right side of an assignment, to a name that keeps the result, which is itself a
// statement of the function's body and ends before the send. A deferred call or a goroutine would
// run it late or at no set time, and a read inside a condition or another block need not run at all.
// With no goto in the function (repeatable), no path skips a statement of the body to reach a later
// one.
func readThenSend(decl ast.Decl, read *ast.CallExpr, send token.Pos) bool {
	d, ok := decl.(*ast.FuncDecl)
	if !ok || d.Body == nil {
		return false
	}
	return slices.ContainsFunc(d.Body.List, func(s ast.Stmt) bool {
		a, ok := s.(*ast.AssignStmt)
		if !ok || len(a.Rhs) != 1 || a.Rhs[0] != ast.Expr(read) || a.End() >= send {
			return false
		}
		id, ok := a.Lhs[0].(*ast.Ident)
		return ok && id.Name != "_"
	})
}

// repeatable reports whether n can make a statement of its function run more than once: a loop, a
// label or goto, or a function literal.
func repeatable(n ast.Node) bool {
	switch n := n.(type) {
	case *ast.ForStmt, *ast.RangeStmt, *ast.LabeledStmt, *ast.FuncLit:
		return true
	case *ast.BranchStmt:
		return n.Tok == token.GOTO
	}
	return false
}

func TestMachineryCallsAllowlisted(t *testing.T) {
	sawApplier := false
	for name, src := range parsePackage(t) {
		if name == applyFile {
			sawApplier = true
			for _, v := range append(policyViolations(t, name, src, applierPolicy), applierShapeViolations(t, name, src)...) {
				t.Error(v)
			}
			continue
		}
		for _, v := range machineryViolations(t, name, src) {
			t.Error(v)
		}
	}
	if !sawApplier {
		t.Errorf("%s is not in the package: the applier guard checked nothing", applyFile)
	}
	for _, v := range typedMachineryViolations(t, parsePackage(t)) {
		t.Error(v)
	}

	// Controls for the applier's file: each is a body of apply.go the real one must not become.
	applierHead := "package talos\nimport (\n\t\"context\"\n\t\"github.com/siderolabs/talos/pkg/machinery/api/machine\"\n\t\"github.com/siderolabs/talos/pkg/machinery/client\"\n\t\"google.golang.org/grpc\"\n)\n" +
		"var _ = context.Background\nvar _ = grpc.MaxRetryRPCBufferSize\nvar _ machine.ApplyConfigurationRequest\ntype applier struct{ api *client.Client }\n"
	const noReplay = ", grpc.MaxRetryRPCBufferSize(0)"
	const send = "a.api.ApplyConfiguration(ctx, &machine.ApplyConfigurationRequest{Data: b, Mode: machine.ApplyConfigurationRequest_NO_REBOOT}" + noReplay + ")"
	const read = "id, err := readIdentity(ctx, a.api)"
	// readAs is a sending function that makes its identity read as stmts, which hold the send too.
	readAs := func(stmts string) string {
		return "func (a *applier) f(ctx context.Context, b []byte) { " + stmts + " }\n"
	}
	okBody := readAs(read + "; " + send)
	if got := append(policyViolations(t, applyFile, []byte(applierHead+okBody), applierPolicy), applierShapeViolations(t, applyFile, []byte(applierHead+okBody))...); len(got) != 0 {
		t.Errorf("the clean applier control is flagged: %q", got)
	}
	for name, c := range map[string]struct {
		body string
		want string
	}{
		"dry run":                {"func (a *applier) f(ctx context.Context, b []byte) { a.api.ApplyConfiguration(ctx, &machine.ApplyConfigurationRequest{Data: b, Mode: machine.ApplyConfigurationRequest_NO_REBOOT, DryRun: true}" + noReplay + ") }\n", "a field other than Data and Mode"},
		"try mode":               {"func (a *applier) f(ctx context.Context, b []byte) { a.api.ApplyConfiguration(ctx, &machine.ApplyConfigurationRequest{Data: b, Mode: machine.ApplyConfigurationRequest_TRY}" + noReplay + ") }\n", "is not machine.ApplyConfigurationRequest_NO_REBOOT"},
		"reboot mode":            {"func (a *applier) f(ctx context.Context, b []byte) { a.api.ApplyConfiguration(ctx, &machine.ApplyConfigurationRequest{Data: b, Mode: machine.ApplyConfigurationRequest_REBOOT}" + noReplay + ") }\n", "is not machine.ApplyConfigurationRequest_NO_REBOOT"},
		"mode left out":          {"func (a *applier) f(ctx context.Context, b []byte) { a.api.ApplyConfiguration(ctx, &machine.ApplyConfigurationRequest{Data: b}" + noReplay + ") }\n", "does not set both Data and Mode"},
		"positional":             {"func (a *applier) f(ctx context.Context, b []byte) { a.api.ApplyConfiguration(ctx, &machine.ApplyConfigurationRequest{}" + noReplay + ") }\n", "does not set both Data and Mode"},
		"a second call":          {okBody + strings.Replace(okBody, "f(", "g(", 1), "2 ApplyConfiguration selections"},
		"a second identity read": {readAs(read + "; id, err = readIdentity(ctx, a.api); " + send), "2 calls of readIdentity"},
		"an identity read of another function": {okBody + "func (a *applier) r(ctx context.Context) { readIdentity(ctx, a.api) }\n",
			"2 calls of readIdentity"},
		"no identity read":                              {readAs(send), "0 calls of readIdentity"},
		"the identity read after the send":              {readAs(send + "; " + read), "before the send"},
		"the identity read deferred":                    {readAs("defer readIdentity(ctx, a.api); " + send), "before the send"},
		"the identity read in a goroutine":              {readAs("go readIdentity(ctx, a.api); " + send), "before the send"},
		"the identity read under a condition":           {readAs("if b == nil { " + read + " }; " + send), "before the send"},
		"the identity read in a block":                  {readAs("{ " + read + " }; " + send), "before the send"},
		"the identity read in a switch":                 {readAs("switch { case b == nil: " + read + " }; " + send), "before the send"},
		"the identity read discarded":                   {readAs("_, _ = readIdentity(ctx, a.api); " + send), "before the send"},
		"the identity read not assigned":                {readAs("readIdentity(ctx, a.api); " + send), "before the send"},
		"the identity read in the send's own statement": {readAs("id, err := use(readIdentity(ctx, a.api), " + send + ")"), "before the send"},
		"the identity read in a loop":                   {readAs("for range 2 { " + read + " }; " + send), "could run the identity read twice"},
		"the identity read jumped back to": {"func (a *applier) f(ctx context.Context, b []byte) {\nagain:\n\t" + read + "\n\tif b == nil {\n\t\tgoto again\n\t}\n\t" + send + "\n}\n",
			"could run the identity read twice"},
		"a method value sent twice": {"func (a *applier) f(ctx context.Context, b []byte) {\n\tsend := a.api.ApplyConfiguration\n" +
			"\treq := &machine.ApplyConfigurationRequest{Data: b, Mode: machine.ApplyConfigurationRequest_NO_REBOOT}\n\treq.DryRun = true\n\tsend(ctx, req)\n\tsend(ctx, req)\n}\n", "0 direct calls"},
		"a request held in a variable": {"func (a *applier) f(ctx context.Context, b []byte) {\n" +
			"\treq := &machine.ApplyConfigurationRequest{Data: b, Mode: machine.ApplyConfigurationRequest_NO_REBOOT}\n\treq.TryModeTimeout = nil\n\ta.api.ApplyConfiguration(ctx, req" + noReplay + ")\n}\n", "is called other than as"},
		"no replay guard":          {"func (a *applier) f(ctx context.Context, b []byte) { a.api.ApplyConfiguration(ctx, &machine.ApplyConfigurationRequest{Data: b, Mode: machine.ApplyConfigurationRequest_NO_REBOOT}) }\n", "is called other than as"},
		"a retry buffer left open": {"func (a *applier) f(ctx context.Context, b []byte) { a.api.ApplyConfiguration(ctx, &machine.ApplyConfigurationRequest{Data: b, Mode: machine.ApplyConfigurationRequest_NO_REBOOT}, grpc.MaxRetryRPCBufferSize(1024)) }\n", "is called other than as"},
		"another call option":      {"func (a *applier) f(ctx context.Context, b []byte) { a.api.ApplyConfiguration(ctx, &machine.ApplyConfigurationRequest{Data: b, Mode: machine.ApplyConfigurationRequest_NO_REBOOT}, grpc.WaitForReady(true)) }\n", "is called other than as"},
		"a reboot":                 {okBody + "func (a *applier) r(ctx context.Context) { a.api.Reboot(ctx) }\n", "Reboot is denied"},
		"a reset":                  {okBody + "func (a *applier) r(ctx context.Context) { a.api.Reset(ctx, false) }\n", "Reset is denied"},
		"a read":                   {okBody + "func (a *applier) r(ctx context.Context) { a.api.Version(ctx) }\n", "api.Version is not allowlisted"},
		"a sub-client":             {okBody + "func (a *applier) r() { _ = a.api.MachineClient }\n", "MachineClient is denied"},
		"client escapes":           {okBody + "func g(a *applier) any { return a.api }\n", "the api field is used bare"},
		"the client lent elsewhere": {okBody + "func (a *applier) r(ctx context.Context) { other(ctx, a.api) }\n",
			"the api field is used bare"},
		"the client as the lender's first argument": {okBody + "func (a *applier) r(ctx context.Context) { readIdentity(a.api, ctx) }\n",
			"the api field is used bare"},
		"a local function spelled like the lender": {okBody + "func (a *applier) r(ctx context.Context, readIdentity func(context.Context, any)) { readIdentity(ctx, a.api) }\n",
			"the api field is used bare"},
		"a lender of its own": {okBody + "func readIdentity(ctx context.Context, c *client.Client) {}\n", "client.Client used other than"},
		"a state read":        {okBody + "func (a *applier) r(ctx context.Context) { _ = a.api.COSI }\n", "COSI is used other than"},
		"a dialer of another kind": {okBody + "func g(ctx context.Context) { c, err := client.New(ctx, client.WithGRPCDialOptions(grpc.WithContextDialer(nil))) }\n",
			"is not called with exactly one grpc.WithContextDialer(dialOnce())"},
		"a second dial option": {okBody + "func g(ctx context.Context) { c, err := client.New(ctx, client.WithGRPCDialOptions(grpc.WithContextDialer(dialOnce()), grpc.WithContextDialer(dialOnce()))) }\n",
			"is not called with exactly one grpc.WithContextDialer(dialOnce())"},
		"another dial option": {okBody + "func g(ctx context.Context) { c, err := client.New(ctx, client.WithGRPCDialOptions(grpc.WithAuthority(\"x\"))) }\n",
			"grpc.WithAuthority is not allowlisted"},
		"a local dialer spelled alike": {okBody + "func g(ctx context.Context, dialOnce func() any) { c, err := client.New(ctx, client.WithGRPCDialOptions(grpc.WithContextDialer(dialOnce()))) }\n",
			"is not called with exactly one grpc.WithContextDialer(dialOnce())"},
	} {
		src := []byte(applierHead + c.body)
		got := strings.Join(append(policyViolations(t, applyFile, src, applierPolicy), applierShapeViolations(t, applyFile, src)...), "\n")
		if !strings.Contains(got, c.want) {
			t.Errorf("applier control %s: no violation %q in:\n%s", name, c.want, got)
		}
		t.Logf("applier control %s: flagged", name)
	}
	// The exemption is the file's name: the same sending body anywhere else is the denied call, and
	// a typed selection of the call in another file is outside the reader's members.
	if got := machineryViolations(t, "other.go", []byte(applierHead+okBody)); len(got) == 0 {
		t.Error("control: a sender outside apply.go is not flagged")
	}
	if got := typedMachineryViolations(t, map[string][]byte{"control.go": []byte("package talos\nimport (\n\t\"context\"\n\t\"github.com/siderolabs/talos/pkg/machinery/client\"\n)\nfunc f(ctx context.Context, c *client.Client) { c.ApplyConfiguration(ctx, nil) }\n")}); len(got) != 1 {
		t.Errorf("typed control: ApplyConfiguration outside apply.go: %q, want one violation", got)
	}
	if got := typedMachineryViolations(t, map[string][]byte{applyFile: []byte("package talos\nimport (\n\t\"context\"\n\t\"github.com/siderolabs/talos/pkg/machinery/client\"\n)\nfunc f(ctx context.Context, c *client.Client) { c.RebootWithResponse(ctx) }\n")}); len(got) != 1 {
		t.Errorf("typed control: another member in apply.go: %q, want one violation", got)
	}
	// Typed controls: each type-checks, and reaches a member outside the allowlist by a spelling
	// the syntactic checks do not resolve.
	typedHead := "package talos\nimport (\n\t\"context\"\n\t\"github.com/siderolabs/talos/pkg/machinery/client\"\n)\nvar _ = context.Background\n"
	for name, body := range map[string]string{
		"constructor aliased": "func f(ctx context.Context) { mk := client.New; c, _ := mk(ctx); c.RebootWithResponse(ctx) }\n",
		"client embedded":     "type wrap struct{ *client.Client }\nfunc (w wrap) f(ctx context.Context) { w.Kubeconfig(ctx) }\n",
		"helper in a file":    "func get(ctx context.Context) *client.Client { c, _ := client.New(ctx); return c }\nfunc f(ctx context.Context) { get(ctx).EtcdStatus(ctx) }\n",
	} {
		got := typedMachineryViolations(t, map[string][]byte{"control.go": []byte(typedHead + body)})
		if len(got) != 1 {
			t.Errorf("typed control %s: %q, want one violation", name, got)
		}
		t.Logf("typed control %s: %q", name, got)
	}
	head := "package talos\nimport (\n\t\"context\"\n\t\"github.com/cosi-project/runtime/pkg/safe\"\n\t\"github.com/siderolabs/talos/pkg/machinery/client\"\n\tcfgres \"github.com/siderolabs/talos/pkg/machinery/resources/config\"\n)\n" +
		"var _ = context.Background\nvar _ = safe.StateGetByID[*cfgres.MachineConfig]\ntype reader struct{ api *client.Client }\n"
	controls := map[string]struct {
		body string
		want []string
	}{
		"apply and a COSI destroy": {
			"func (r *reader) f(ctx context.Context) { r.api.ApplyConfiguration(ctx, nil); r.api.COSI.Destroy(ctx, nil) }\n",
			[]string{"ApplyConfiguration is denied", "api.ApplyConfiguration is not allowlisted", "Destroy is denied", "COSI is used other than"},
		},
		"method value":          {"func (r *reader) f() { g := r.api.Reboot; _ = g }\n", []string{"api.Reboot is not allowlisted"}},
		"COSI in a variable":    {"func (r *reader) f() { s := r.api.COSI; _ = s }\n", []string{"COSI is used other than"}},
		"client passed on":      {"func (r *reader) f() { h(r.api) }\nfunc h(any) {}\n", []string{"the api field is used bare"}},
		"client behind any":     {"func (r *reader) f() any { return r.api }\n", []string{"the api field is used bare"}},
		"other safe call":       {"func (r *reader) f() { safe.StateList[*cfgres.MachineConfig](nil, nil, nil) }\n", []string{"safe.StateList is not allowlisted"}},
		"other client option":   {"var _ = client.WithDefaultConfig\n", []string{"client.WithDefaultConfig is not allowlisted"}},
		"talosconfig path":      {"var _ = client.WithConfigFromFile\n", []string{"client.WithConfigFromFile is not allowlisted"}},
		"node metadata":         {"func f(ctx context.Context) { _ = client.WithNode(ctx, \"n\"); _ = client.WithNodes(ctx, \"n\") }\n", []string{"client.WithNode is not allowlisted", "client.WithNodes is not allowlisted"}},
		"client.New escapes":    {"func f(ctx context.Context) any { c, _ := client.New(ctx); return c }\n", []string{"escapes"}},
		"client.New elsewhere":  {"type other struct{ api any }\nfunc f(ctx context.Context) any { c, _ := client.New(ctx); return other{api: c} }\n", []string{"stored other than in reader's api field"}},
		"client.New sub-client": {"func f(ctx context.Context) { c, _ := client.New(ctx); _ = c.MachineClient }\n", []string{"MachineClient is denied", "used as c.MachineClient"}},
		"client type elsewhere": {"var other *client.Client\n", []string{"client.Client used other than"}},
		"constructor aliased":   {"func f(ctx context.Context) { mk := client.New; c, _ := mk(ctx); c.RebootWithResponse(ctx) }\n", []string{"client.New is used other than"}},
		"client.New in a var":   {"var c, _ = client.New(nil)\n", []string{"client.New is used other than"}},
		"client.New passed on":  {"func f(ctx context.Context) any { return must(client.New(ctx)) }\nfunc must(a any, _ error) any { return a }\n", []string{"client.New is used other than"}},
		"unlisted import":       {"", nil},
	}
	for name, c := range controls {
		src := head + c.body
		if name == "unlisted import" {
			src = strings.Replace(head, "import (\n", "import (\n\t\"github.com/siderolabs/talos/pkg/machinery/api/machine\"\n", 1) + "var _ machine.ApplyConfigurationRequest\n"
			c.want = []string{"import github.com/siderolabs/talos/pkg/machinery/api/machine is not allowlisted"}
		}
		got := strings.Join(machineryViolations(t, "control.go", []byte(src)), "\n")
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("control %s: no violation %q in:\n%s", name, w, got)
			}
		}
		t.Logf("control %s: flagged %d violation(s)", name, strings.Count(got, "\n")+1)
	}
	// Control for the controls: the head alone, which uses only allowlisted names, is clean.
	if got := machineryViolations(t, "control.go", []byte(head)); len(got) != 0 {
		t.Errorf("the clean control head is flagged: %q", got)
	}
}

var discoverSurface = []string{
	"Candidate", "Candidate.Address", "Candidate.Answered",
	"CheckEndpoint", "Discover", "DiscoverLimited", "DiscoverListed", "Endpoints", "ErrNoEndpoint", "ErrUnknownContext", "Member", "Member.Address", "Member.Answered",
	"Member.Candidates", "Member.Hostname",
	"Member.NodeID", "Member.Platform", "Member.Role", "Member.SMBIOSUUID", "Member.Uncertain", "OneContext", "ResolveEndpoint", "Result", "Result.ClusterID", "Result.Contract",
	"Result.Cut", "Result.Endpoint", "Result.KubernetesEndpoint", "Result.Members", "Result.ResolvedFrom", "Result.Supported", "Result.Version",
	"SupportedContracts", "TooManyMembers", "TooManyMembers.Error", "TooManyMembers.Limit", "node.close",
	"shared.alone", "shared.endpoint", "shared.is", "shared.listed",
}

// TestDiscoverCallsAllowlisted holds internal/talos/discover, which the CLI links, to
// discoverPolicy: the same shape as Reader's guard, with the list reads and the two resource
// types the discovery needs and nothing that changes a node. It also holds the package to its
// exported surface.
func TestDiscoverCallsAllowlisted(t *testing.T) {
	srcs := parseDir(t, discoverDir)
	for name, src := range srcs {
		for _, v := range policyViolations(t, name, src, discoverPolicy) {
			t.Error(v)
		}
	}
	for _, v := range typedViolationsIn(t, srcs, discoverPackage) {
		t.Error(v)
	}
	if got := exportedSurface(t, srcs); !slices.Equal(got, discoverSurface) {
		t.Errorf("surface\n got %q\nwant %q", got, discoverSurface)
	}

	// Controls. The head uses every name the policy adds; it is clean under discoverPolicy and
	// flagged under Reader's, so the additions are what loosens the guard and nothing else.
	head := "package discover\nimport (\n\t\"context\"\n\t\"github.com/cosi-project/runtime/pkg/safe\"\n\t\"github.com/siderolabs/talos/pkg/machinery/client\"\n" +
		"\t\"github.com/siderolabs/talos/pkg/machinery/resources/cluster\"\n\t\"github.com/siderolabs/talos/pkg/machinery/resources/k8s\"\n\t\"github.com/siderolabs/talos/pkg/machinery/resources/runtime\"\n)\n" +
		"var _ = context.Background\nvar _ = safe.StateListAll[*cluster.Member]\nvar _ *k8s.KubePrismEndpoints\nvar _ *runtime.PlatformMetadata\ntype node struct{ api *client.Client }\n"
	if got := policyViolations(t, "control.go", []byte(head), discoverPolicy); len(got) != 0 {
		t.Errorf("the clean discover control is flagged: %q", got)
	}
	under := strings.Join(policyViolations(t, "control.go", []byte(head), readerPolicy), "\n")
	for _, want := range []string{"safe.StateListAll is not allowlisted", "cluster.Member is not allowlisted", "k8s is not allowlisted", "runtime is not allowlisted"} {
		if !strings.Contains(under, want) {
			t.Errorf("Reader's policy does not flag %q in the discover control:\n%s", want, under)
		}
	}
	for name, c := range map[string]struct{ body, want string }{
		"another safe call":     {"var _ = safe.StateList[*cluster.Member]\n", "safe.StateList is not allowlisted"},
		"another runtime type":  {"var _ = runtime.NewKmsgLogConfig\n", "runtime.NewKmsgLogConfig is not allowlisted"},
		"another cluster type":  {"var _ = cluster.NewAffiliate\n", "cluster.NewAffiliate is not allowlisted"},
		"another k8s type":      {"var _ = k8s.NewAPIServerConfig\n", "k8s.NewAPIServerConfig is not allowlisted"},
		"an apply":              {"func (n *node) f(ctx context.Context) { n.api.ApplyConfiguration(ctx, nil) }\n", "ApplyConfiguration is denied"},
		"a COSI destroy":        {"func (n *node) f(ctx context.Context) { n.api.COSI.Destroy(ctx, nil) }\n", "Destroy is denied"},
		"a COSI create":         {"func (n *node) f(ctx context.Context) { n.api.COSI.Create(ctx, nil) }\n", "Create is denied"},
		"node metadata":         {"func f(ctx context.Context) { _ = client.WithNode(ctx, \"n\") }\n", "client.WithNode is not allowlisted"},
		"COSI in a variable":    {"func (n *node) f() { s := n.api.COSI; _ = s }\n", "COSI is used other than"},
		"the client handed out": {"func (n *node) f() any { return n.api }\n", "the api field is used bare"},
	} {
		got := strings.Join(policyViolations(t, "control.go", []byte(head+c.body), discoverPolicy), "\n")
		if !strings.Contains(got, c.want) {
			t.Errorf("discover control %s: no violation %q in:\n%s", name, c.want, got)
		}
	}
	// The type-checked guard reaches a member outside the allowlist by a spelling the syntactic
	// check does not follow.
	typed := "package discover\nimport (\n\t\"context\"\n\t\"github.com/siderolabs/talos/pkg/machinery/client\"\n)\nfunc f(ctx context.Context, c *client.Client) { c.RebootWithResponse(ctx) }\n"
	if got := typedViolationsIn(t, map[string][]byte{"control.go": []byte(typed)}, discoverPackage); len(got) != 1 {
		t.Errorf("typed control in the discover package: %q, want one violation", got)
	}
}

// guarded are the imports only this package may hold: the machinery client, its machine API (the
// mutating RPCs' request types) and COSI's state and safe packages (the writers).
var guarded = []string{
	machineryClient,
	"github.com/siderolabs/talos/pkg/machinery/api/machine",
	"github.com/cosi-project/runtime/pkg/state",
	cosiSafe,
}

// moduleRoot is the directory holding go.mod, found upward from the working directory.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if parent := filepath.Dir(dir); parent != dir {
			dir = parent
			continue
		}
		t.Fatal("no go.mod above the working directory")
	}
}

// sourceRoots are the root module's own Go trees. The walk never starts at the module root: that
// would enter experiments/ (other modules) and any worktree checked out under the root.
var sourceRoots = []string{"cmd", "internal", "fixtures/oidc"}

// walkGo calls fn with each .go file under the source roots, by its slash path relative to root.
func walkGo(t *testing.T, root string, fn func(rel string, src []byte)) {
	t.Helper()
	n := 0
	for _, r := range sourceRoots {
		err := filepath.WalkDir(filepath.Join(root, r), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") {
				return err
			}
			src, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			n++
			fn(filepath.ToSlash(rel), src)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if n < 20 {
		t.Fatalf("the walk read %d files: is it rooted at the module?", n)
	}
}

func importViolations(t *testing.T, rel string, src []byte) []string {
	t.Helper()
	if strings.HasPrefix(rel, "internal/talos/") {
		return nil
	}
	f, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, im := range f.Imports {
		p, _ := strconv.Unquote(im.Path.Value)
		if slices.Contains(guarded, p) {
			out = append(out, rel+" imports "+p)
		}
	}
	return out
}

func TestMachineryImportedOnlyHere(t *testing.T) {
	walkGo(t, moduleRoot(t), func(rel string, src []byte) {
		for _, v := range importViolations(t, rel, src) {
			t.Error(v)
		}
	})
	control := []byte("package ingest\nimport \"github.com/siderolabs/talos/pkg/machinery/client\"\nvar _ client.Client\n")
	if got := importViolations(t, "internal/ingest/x.go", control); len(got) != 1 {
		t.Fatalf("control not flagged: %q", got)
	}
	t.Logf("control: internal/ingest/x.go importing the machinery client is flagged")
}

const modulePath = "github.com/ginsys/bronzeward"

// bytesViolations reports every reference to this package's Bytes method (Config.Bytes) — a call,
// a method value or a method expression, by any spelling of the receiver — in the package at
// path, unless it is this package or internal/ingest.
func bytesViolations(fset *token.FileSet, path string, info *types.Info) []string {
	for _, ok := range []string{thisPackage, modulePath + "/internal/ingest"} {
		if path == ok || strings.HasPrefix(path, ok+"/") {
			return nil
		}
	}
	var out []string
	for sel, s := range info.Selections {
		if f, ok := s.Obj().(*types.Func); ok && f.Pkg() != nil && f.Pkg().Path() == thisPackage && f.Name() == "Bytes" {
			out = append(out, fmt.Sprintf("%s: Config.Bytes in %s", fset.Position(sel.Sel.Pos()), path))
		}
	}
	return out
}

// senderFile reports whether pos is in internal/api's dispatch sender, the one file outside
// internal/talos and internal/provider that may send a mutating request or read the artifact.
func senderFile(fset *token.FileSet, path string, pos token.Pos) bool {
	return path == modulePath+"/internal/api" && filepath.Base(fset.Position(pos).Filename) == "sender.go"
}

// artifactBytesViolations reports every reference to provider.ArtifactBytes — the one way out of a
// decrypted artifact, a function so that no interface can reach it — by any spelling (a call, a
// function value, an alias of the package), in the package at path, unless it is that package or
// the dispatch sender's file in internal/api: the plaintext reaches a request only there.
func artifactBytesViolations(fset *token.FileSet, path string, info *types.Info) []string {
	providerPkg := modulePath + "/internal/provider"
	if path == providerPkg {
		return nil
	}
	var out []string
	for id, obj := range info.Uses {
		f, ok := obj.(*types.Func)
		if !ok || f.Pkg() == nil || f.Pkg().Path() != providerPkg || f.Name() != "ArtifactBytes" {
			continue
		}
		if senderFile(fset, path, id.Pos()) {
			continue
		}
		out = append(out, fmt.Sprintf("%s: provider.ArtifactBytes in %s", fset.Position(id.Pos()), path))
	}
	return out
}

// applyNoRebootViolations reports every selection of a method named ApplyNoReboot — a call, a
// method value or a method expression, on Applier, its implementation or any interface or type
// that mirrors it — in the package at path, unless it is internal/talos (and its tests) or the
// dispatch sender's file in internal/api. Constructing an Applier is already held to the sender
// (dialApplierViolations); this holds the use of one, which a value passed on would otherwise
// reach from anywhere. The name is matched, not the package, so a local interface with the same
// method cannot stand in for the real one.
func applyNoRebootViolations(fset *token.FileSet, path string, info *types.Info) []string {
	if path == thisPackage || strings.HasPrefix(path, thisPackage+"/") {
		return nil
	}
	var out []string
	for sel, s := range info.Selections {
		if s.Obj().Name() != "ApplyNoReboot" || senderFile(fset, path, sel.Sel.Pos()) {
			continue
		}
		out = append(out, fmt.Sprintf("%s: ApplyNoReboot in %s", fset.Position(sel.Sel.Pos()), path))
	}
	return out
}

// packageViolations type-checks a listed package, with its in-package tests, and its external test
// package, reading imports from exports, and reports their references to Config.Bytes. The
// external test imports the `p [p.test]` variant when the listing has one (go list -test makes it
// for a package with in-package tests, and for a main package even without them); otherwise it
// imports p as built.
func packageViolations(t *testing.T, exports map[string]string, p listedPackage) []string {
	t.Helper()
	var out []string
	for path, names := range map[string][]string{p.ImportPath: append(slices.Clone(p.GoFiles), p.TestGoFiles...), p.ImportPath + "_test": p.XTestGoFiles} {
		if len(names) == 0 {
			continue
		}
		srcs := map[string][]byte{}
		for _, name := range names {
			src, err := os.ReadFile(filepath.Join(p.Dir, name))
			if err != nil {
				t.Fatal(err)
			}
			srcs[filepath.Join(p.Dir, name)] = src
		}
		fset := token.NewFileSet()
		var under map[string]string
		if variant := p.ImportPath + " [" + p.ImportPath + ".test]"; path != p.ImportPath && exports[variant] != "" {
			under = map[string]string{p.ImportPath: variant}
		}
		_, info := typeCheck(t, fset, path, parseSources(t, fset, srcs), exports, under, nil)
		out = append(out, bytesViolations(fset, p.ImportPath, info)...)
		out = append(out, artifactBytesViolations(fset, p.ImportPath, info)...)
		out = append(out, applyNoRebootViolations(fset, p.ImportPath, info)...)
	}
	return out
}

func TestConfigBytesCallers(t *testing.T) {
	pkgs := goList(t)
	exports := listedExports(t)
	n := 0
	for _, p := range pkgs {
		if p.ForTest != "" || !strings.HasPrefix(p.ImportPath, modulePath+"/") || strings.ContainsAny(p.ImportPath, " ") || strings.HasSuffix(p.ImportPath, ".test") {
			continue
		}
		n++
		for _, v := range packageViolations(t, exports, p) {
			t.Error(v)
		}
	}
	if n < 10 {
		t.Fatalf("checked %d of the module's packages: is the listing rooted at the module?", n)
	}

	// Controls: an external test package of internal/api, from synthetic source. With the listing's
	// `api [api.test]` entry it imports that variant, which alone has the in-package tests'
	// TestReplay; with the entry taken out, as for a package whose tests are all external, it
	// imports api as built. Each still has its Config.Bytes call flagged.
	api := modulePath + "/internal/api"
	xtest := func(src string) listedPackage {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "x_test.go"), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		return listedPackage{ImportPath: api, Dir: dir, XTestGoFiles: []string{"x_test.go"}}
	}
	leak := "package api_test\nimport (\n\t\"" + api + "\"\n\t\"" + thisPackage + "\"\n)\nfunc leak(c talos.Config) []byte { return c.Bytes() }\n"
	if got := packageViolations(t, exports, xtest(leak+"var _ = api.TestReplay\n")); len(got) != 1 {
		t.Errorf("control: an external test using an in-package test's name: %q", got)
	}
	external := maps.Clone(exports)
	delete(external, api+" ["+api+".test]")
	if got := packageViolations(t, external, xtest(leak+"var _ = api.New\n")); len(got) != 1 {
		t.Errorf("control: an external test of a package without in-package tests: %q", got)
	}

	// Controls: each type-checks and reaches Config.Bytes without naming it in a file that imports
	// this package, or in a package that imports it at all.
	imp := "import \"" + thisPackage + "\"\n"
	check := func(path string, given map[string]*types.Package, srcs ...string) ([]string, *types.Package) {
		files := map[string][]byte{}
		for i, s := range srcs {
			files[fmt.Sprintf("control%d.go", i)] = []byte(s)
		}
		fset := token.NewFileSet()
		pkg, info := typeCheck(t, fset, path, parseSources(t, fset, files), exports, nil, given)
		return bytesViolations(fset, path, info), pkg
	}
	ingest, holder := modulePath+"/internal/ingest", modulePath+"/internal/holder"
	alias := []string{"package api\n" + imp + "type observed = talos.Config\n", "package api\nfunc leak(c observed) []byte { return c.Bytes() }\n"}
	if got, _ := check(api, nil, alias...); len(got) != 1 {
		t.Errorf("control: an alias in another file: %q", got)
	}
	if got, _ := check(api, nil, "package api\n"+imp+"var leak = talos.Config.Bytes\n"); len(got) != 1 {
		t.Errorf("control: a method expression: %q", got)
	}
	_, hp := check(holder, nil, "package holder\n"+imp+"type Holder struct{ talos.Config }\nfunc Get() Holder { return Holder{} }\n")
	if got, _ := check(api, map[string]*types.Package{holder: hp}, "package api\nimport \""+holder+"\"\nfunc leak() []byte { return holder.Get().Bytes() }\n"); len(got) != 1 {
		t.Errorf("control: an embedding from a package that does not import talos: %q", got)
	}
	if got, _ := check(ingest, nil, strings.ReplaceAll(alias[0], "package api", "package ingest"), strings.ReplaceAll(alias[1], "package api", "package ingest")); len(got) != 0 {
		t.Errorf("internal/ingest flagged: %q", got)
	}
	t.Logf("checked %d packages; controls: an external test with and without in-package tests, an alias in another file, a method expression and an embedded Config from another package are flagged; internal/ingest is not", n)

	// Controls for provider.ArtifactBytes and ApplyNoReboot: the decrypted artifact's bytes leave
	// provider, and a mutating request is sent, only in the dispatch sender's file. Each control
	// type-checks against the real provider and talos packages.
	providerPkg := modulePath + "/internal/provider"
	typed := func(path string, files map[string]string, check func(*token.FileSet, string, *types.Info) []string) []string {
		srcs := map[string][]byte{}
		for name, s := range files {
			srcs[name] = []byte(s)
		}
		fset := token.NewFileSet()
		_, info := typeCheck(t, fset, path, parseSources(t, fset, srcs), exports, nil, nil)
		return check(fset, path, info)
	}
	use := "package api\nimport \"" + providerPkg + "\"\nfunc Send(a provider.Artifact) []byte { return provider.ArtifactBytes(a) }\n"
	if got := typed(api, map[string]string{"sender.go": use}, artifactBytesViolations); len(got) != 0 {
		t.Errorf("control: internal/api's sender.go is flagged: %q", got)
	}
	for name, files := range map[string]map[string]string{
		"another file in internal/api": {"other.go": use},
		"a function value":             {"other.go": "package api\nimport \"" + providerPkg + "\"\nvar leak = provider.ArtifactBytes\n"},
		"an aliased import":            {"other.go": "package api\nimport p \"" + providerPkg + "\"\nfunc leak(a p.Artifact) []byte { return p.ArtifactBytes(a) }\n"},
		"an aliased type":              {"sender.go": "package api\n", "other.go": "package api\nimport \"" + providerPkg + "\"\ntype a2 = provider.Artifact\nfunc leak(a a2) []byte { return provider.ArtifactBytes(a) }\n"},
	} {
		if got := typed(api, files, artifactBytesViolations); len(got) != 1 {
			t.Errorf("control %s: %q, want one violation", name, got)
		}
	}
	if got := typed(modulePath+"/internal/ingest", map[string]string{"sender.go": strings.Replace(use, "package api", "package ingest", 1)}, artifactBytesViolations); len(got) != 1 {
		t.Errorf("control: a file named sender.go outside internal/api: %q, want one violation", got)
	}

	// An Applier's use: the sender's file only; any other file, a function that takes one, a method
	// value or expression, and an interface that mirrors it are flagged.
	send := "package api\nimport (\n\t\"context\"\n\t\"" + thisPackage + "\"\n)\nvar _ = context.Background\n"
	sendCall := send + "func Send(ctx context.Context, a talos.Applier, b []byte) (talos.Response, error) { return a.ApplyNoReboot(ctx, b, nil) }\n"
	if got := typed(api, map[string]string{"sender.go": sendCall}, applyNoRebootViolations); len(got) != 0 {
		t.Errorf("control: internal/api's sender.go is flagged for ApplyNoReboot: %q", got)
	}
	for name, files := range map[string]map[string]string{
		"a function that takes an Applier": {"sender.go": "package api\n", "adopter.go": sendCall},
		"a method value":                   {"adopter.go": send + "func leak(a talos.Applier) any { return a.ApplyNoReboot }\n"},
		"a method expression":              {"adopter.go": send + "var leak = talos.Applier.ApplyNoReboot\n"},
		"a mirroring interface": {"adopter.go": send + "type sink interface {\n\tApplyNoReboot(context.Context, []byte, func(talos.Identity) bool) (talos.Response, error)\n}\n" +
			"func leak(ctx context.Context, s sink) { s.ApplyNoReboot(ctx, nil, nil) }\n"},
	} {
		if got := typed(api, files, applyNoRebootViolations); len(got) != 1 {
			t.Errorf("control %s: %q, want one violation", name, got)
		}
	}
	if got := typed(thisPackage, map[string]string{"x.go": "package talos\nimport \"context\"\ntype sender interface{ ApplyNoReboot(context.Context, []byte) error }\nfunc leak(ctx context.Context, a sender) { a.ApplyNoReboot(ctx, nil) }\n"}, applyNoRebootViolations); len(got) != 0 {
		t.Errorf("control: internal/talos is flagged: %q", got)
	}
}

// dialApplierViolations reports every reference to this package's DialApplier — the one way to
// obtain a client that sends a mutating request — outside internal/talos and the dispatch sender's
// file, and every dot-import of this package outside internal/talos (which would hide the
// qualifier).
func dialApplierViolations(t *testing.T, rel string, src []byte) []string {
	t.Helper()
	if strings.HasPrefix(rel, "internal/talos/") || rel == "internal/api/sender.go" {
		return nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	local := ""
	var out []string
	for _, im := range f.Imports {
		if p, _ := strconv.Unquote(im.Path.Value); p != thisPackage {
			continue
		}
		local = "talos"
		if im.Name != nil {
			local = im.Name.Name
		}
		if local == "." {
			out = append(out, rel+" dot-imports "+thisPackage)
		}
	}
	if local == "" {
		return out
	}
	ast.Inspect(f, func(n ast.Node) bool {
		if s, ok := n.(*ast.SelectorExpr); ok && s.Sel.Name == "DialApplier" {
			out = append(out, fmt.Sprintf("%s: DialApplier outside internal/api/sender.go", fset.Position(s.Sel.Pos())))
		}
		return true
	})
	return out
}

func TestDialApplierCallers(t *testing.T) {
	walkGo(t, moduleRoot(t), func(rel string, src []byte) {
		for _, v := range dialApplierViolations(t, rel, src) {
			t.Error(v)
		}
	})
	call := "package api\nimport \"" + thisPackage + "\"\nvar _ = talos.DialApplier\n"
	for name, c := range map[string]struct{ rel, src string }{
		"another file in internal/api": {"internal/api/adopter.go", call},
		"a command":                    {"cmd/bronzeward/main.go", strings.Replace(call, "package api", "package main", 1)},
		"an aliased import":            {"internal/ingest/x.go", "package ingest\nimport tc \"" + thisPackage + "\"\nvar _ = tc.DialApplier\n"},
		"a dot import":                 {"internal/ingest/x.go", "package ingest\nimport . \"" + thisPackage + "\"\n"},
		"a test file":                  {"internal/api/sender_test.go", call},
	} {
		if got := dialApplierViolations(t, c.rel, []byte(c.src)); len(got) == 0 {
			t.Errorf("control %s: not flagged", name)
		}
	}
	if got := dialApplierViolations(t, "internal/api/sender.go", []byte(call)); len(got) != 0 {
		t.Errorf("control: the sender's file is flagged: %q", got)
	}
	if got := dialApplierViolations(t, "internal/api/adopter.go", []byte("package api\nimport \""+thisPackage+"\"\nvar _ = talos.Dial\n")); len(got) != 0 {
		t.Errorf("control: Dial is flagged: %q", got)
	}
}

// TestDialOptionGuard: the allowlist holds one gRPC dial option, the server name, as the only argument
// of client.WithGRPCDialOptions, in the Reader's package and in discover's. Each control is a source
// the guard must report, and the clean one is not reported, so a checker that stopped matching would
// fail here.
func TestDialOptionGuard(t *testing.T) {
	head := "package p\nimport (\n\t\"context\"\n\t\"net\"\n\t\"github.com/siderolabs/talos/pkg/machinery/client\"\n\t\"google.golang.org/grpc\"\n)\n" +
		"var _ = context.Background\nvar _ net.Conn\n"
	clean := head + "func f(ctx context.Context, n string) { c, err := client.New(ctx,client.WithGRPCDialOptions(grpc.WithAuthority(n))) }\n"
	cases := map[string]struct{ body, want string }{
		"another dial option":                       {"func f(ctx context.Context) { c, err := client.New(ctx,client.WithGRPCDialOptions(grpc.WithContextDialer(nil))) }\n", "grpc.WithContextDialer is not allowlisted"},
		"the server name together with another":     {"func f(ctx context.Context, n string) { c, err := client.New(ctx,client.WithGRPCDialOptions(grpc.WithAuthority(n), grpc.WithContextDialer(nil))) }\n", "grpc.WithContextDialer is not allowlisted"},
		"two server names":                          {"func f(ctx context.Context, n string) { c, err := client.New(ctx,client.WithGRPCDialOptions(grpc.WithAuthority(n), grpc.WithAuthority(n))) }\n", "not called with exactly one grpc.WithAuthority(x)"},
		"an option from a helper":                   {"func f(ctx context.Context) { c, err := client.New(ctx,client.WithGRPCDialOptions(helper())) }\nfunc helper() grpc.DialOption { return nil }\n", "not called with exactly one grpc.WithAuthority(x)"},
		"a spread slice":                            {"func f(ctx context.Context, o []grpc.DialOption) { c, err := client.New(ctx,client.WithGRPCDialOptions(o...)) }\n", "not called with exactly one grpc.WithAuthority(x)"},
		"no option":                                 {"func f(ctx context.Context) { c, err := client.New(ctx,client.WithGRPCDialOptions()) }\n", "not called with exactly one grpc.WithAuthority(x)"},
		"the server name kept in a variable":        {"func f(n string) { _ = grpc.WithAuthority(n) }\n", "grpc.WithAuthority is used other than as an argument of client.WithGRPCDialOptions"},
		"a dial of the connection's own":            {"func f() { _, _ = grpc.NewClient(\"x\") }\n", "grpc.NewClient is not allowlisted"},
		"the option function passed as a value":     {"func f(ctx context.Context) { c, err := client.New(ctx,client.WithGRPCDialOptions(grpc.WithAuthority)) }\n", "not called with exactly one grpc.WithAuthority(x)"},
		"a local variable spelled like the package": {"func f(ctx context.Context, n string) { grpc := box(); c, err := client.New(ctx, client.WithGRPCDialOptions(grpc.WithAuthority(n))) }\nfunc box() struct{ WithAuthority func(string) any } { return struct{ WithAuthority func(string) any }{} }\n", "not called with exactly one grpc.WithAuthority(x)"},
		"a receiver type parameter spelled alike":   {"type box[T any] struct{}\nfunc (_ box[grpc]) option(x grpc) client.OptionFunc { return client.WithGRPCDialOptions(grpc.WithAuthority(x)) }\n", "receiver type parameter grpc has the name of an imported package"},
		"the option without the machinery's setter": {"func f(n string) []grpc.DialOption { return []grpc.DialOption{grpc.WithAuthority(n)} }\n", "grpc.WithAuthority is used other than as an argument of client.WithGRPCDialOptions"},
	}
	for polName, pol := range map[string]policy{"reader": readerPolicy, "discover": discoverPolicy} {
		if got := policyViolations(t, "control.go", []byte(clean), pol); len(got) != 0 {
			t.Errorf("%s: the clean source is flagged: %q", polName, got)
		}
		for name, c := range cases {
			got := strings.Join(policyViolations(t, "control.go", []byte(head+c.body), pol), "\n")
			if !strings.Contains(got, c.want) {
				t.Errorf("%s policy, control %s: no violation %q in:\n%s", polName, name, c.want, got)
			}
		}
	}
	// The applier's one dial option is its dialer: the server name is not allowlisted for it.
	if got := strings.Join(policyViolations(t, "control.go", []byte(clean), applierPolicy), "\n"); !strings.Contains(got, "grpc.WithAuthority is not allowlisted") || !strings.Contains(got, "is not called with exactly one grpc.WithContextDialer(dialOnce())") {
		t.Errorf("the applier's policy does not refuse the server name option:\n%s", got)
	}
}
