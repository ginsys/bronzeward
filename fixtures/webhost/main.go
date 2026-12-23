// Command webhost is the web client's test static host (client contracts §10.1, §10.2): it serves
// the built web package with the response headers web/headers.json holds, proxies /api/v1/ and
// /livez to the server, and answers every other path with the application, but 404 for a file
// missing under assets/. With -redirect-api it answers every API request with a redirect to another
// origin instead (cases TLS-02 and TLS-03).
// Never a deployment host: packaging renders the deployment's configuration from the same file.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "webhost:", err)
		os.Exit(1)
	}
}

type config struct {
	dist, headers, clientConfig string
	issuer, providerOrigins     string
	api, redirectAPI            string
}

func run(args []string) error {
	fs := flag.NewFlagSet("webhost", flag.ContinueOnError)
	listen := fs.String("listen", "127.0.0.1:16000", "listen address; the browser tests pass their block's page port (web/e2e/ports.ts)")
	var c config
	fs.StringVar(&c.dist, "dist", "web/dist", "the built web package")
	fs.StringVar(&c.headers, "headers", "web/headers.json", "the §10.2 header set")
	fs.StringVar(&c.clientConfig, "client-config", "", "file served as /bronzeward-client.json")
	fs.StringVar(&c.issuer, "issuer", "", "the issuer's origin, for form-action and connect-src")
	fs.StringVar(&c.providerOrigins, "provider-origins", "", "further connect-src origins, space-separated: the provider's token and revocation endpoints")
	fs.StringVar(&c.api, "api", "http://127.0.0.1:8080", "the server /api/v1/ and /livez go to")
	fs.StringVar(&c.redirectAPI, "redirect-api", "", "answer every /api/v1/ request with a 307 to this origin instead")
	if err := fs.Parse(args); err != nil {
		return err
	}
	h, err := handler(c)
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: *listen, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	return srv.ListenAndServe()
}

// renderHeaders reads the header set and fills the CSP's two placeholders.
func renderHeaders(file, issuer, providerOrigins string) (map[string]string, error) {
	if issuer == "" {
		return nil, errors.New("-issuer is required: the CSP's form-action and connect-src name it")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var headers map[string]string
	if err := json.Unmarshal(raw, &headers); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	origins := strings.Join(strings.Fields(issuer+" "+providerOrigins), " ")
	for k, v := range headers {
		headers[k] = strings.NewReplacer("{providerOrigins}", origins, "{issuerOrigin}", issuer).Replace(v)
	}
	return headers, nil
}

func handler(c config) (http.Handler, error) {
	headers, err := renderHeaders(c.headers, c.issuer, c.providerOrigins)
	if err != nil {
		return nil, err
	}
	upstream, err := url.Parse(c.api)
	if err != nil {
		return nil, fmt.Errorf("-api: %w", err)
	}
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	// An upstream that closes the connection without an answer (the browser cases' injected drop)
	// closes the browser's connection too, so the page meets a transport failure, not a 502. It
	// writes an interim 100 Continue, then closes with a TCP reset. A browser may send a request
	// again by itself when a connection closes before any byte of an answer: Firefox does on a clean
	// close, even on a new connection, and on a reset once the connection is about a second old (a
	// held answer). An interim answer is a received byte that every browser reads past, so none
	// sends again. Every browser reads a status line cut off before the close as a whole answer over
	// plain HTTP, so nothing of a final answer is written.
	proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			panic(http.ErrAbortHandler)
		}
		_, _ = io.WriteString(conn, "HTTP/1.1 100 Continue\r\n\r\n")
		// The reset discards what the browser has not yet read: it reads the interim answer first.
		time.Sleep(200 * time.Millisecond)
		if tcp, ok := conn.(*net.TCPConn); ok {
			_ = tcp.SetLinger(0)
		}
		_ = conn.Close()
	}
	// A rooted view of the build: a symlink inside it cannot reach a file outside it.
	dist, err := os.OpenRoot(c.dist)
	if err != nil {
		return nil, fmt.Errorf("-dist: %w", err)
	}
	pages := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		// Whole files only: ServeContent's range errors drop Cache-Control, which every page carries.
		r.Header.Del("Range")
		var f *os.File
		var err error
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if r.URL.Path == "/bronzeward-client.json" && c.clientConfig != "" {
			f, err = os.Open(c.clientConfig)
		} else if fi, serr := dist.Stat(name); name == "" || serr != nil || fi.IsDir() {
			// A file of another release is missing, never the application (client contracts §7 item 6.3).
			if strings.HasPrefix(name, "assets/") || (name == "assets" && strings.HasSuffix(r.URL.Path, "/")) {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			f, err = dist.Open("index.html") // every other path is the application (B3)
		} else {
			f, err = dist.Open(name)
		}
		if err != nil {
			http.Error(w, "not built", http.StatusNotFound)
			return
		}
		defer func() { _ = f.Close() }()
		fi, err := f.Stat()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		http.ServeContent(w, r, fi.Name(), time.Time{}, f)
	})
	// No ServeMux: its path-cleaning redirects would answer a page without the headers.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Every connection serves one request. A browser sends a request again by itself when a
		// reused connection closes before any answer, so the page would never meet the injected drop.
		w.Header().Set("Connection", "close")
		switch {
		case r.URL.Path == "/livez", strings.HasPrefix(r.URL.Path, "/api/v1/") && c.redirectAPI == "":
			proxy.ServeHTTP(w, r)
		case strings.HasPrefix(r.URL.Path, "/api/v1/"):
			http.Redirect(w, r, strings.TrimSuffix(c.redirectAPI, "/")+r.URL.RequestURI(), http.StatusTemporaryRedirect)
		default:
			pages.ServeHTTP(w, r)
		}
	}), nil
}
