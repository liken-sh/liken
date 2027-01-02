package main

// providers.go is the server that stands in for every metadata provider, for
// the address of the webhooks, and for the hosts of pictures. It answers from
// the world of the library, in the forms that the providers use, and it keeps
// every request with its order.
//
// The programs ask it by the real names of the providers. The root directory
// of a program has a hosts file that names this server for each of them, and
// the certificate authority of the comparison as the only one (container.go).

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"embed"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"math/big"
	mathrand "math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// The names that the programs ask for.
var providerHosts = []string{
	"api.themoviedb.org", "image.tmdb.org", "www.omdbapi.com", "webservice.fanart.tv", "assets.fanart.tv", "api.tvmaze.com",
	"static.tvmaze.com", "peertube.example", "archive.org", "api.theintrodb.org", "api.introdb.app", "datasets.imdbws.com",
	"query.wikidata.org", "hooks.example", "art.example",
}

// request is one request as the comparison compares it. The query is sorted
// and decoded, so two ways to write one query are equal.
type request struct {
	Container string
	Method    string
	Host      string
	Path      string
	Query     string
	Headers   string
	Body      string
	Status    int
}

func (r request) String() string {
	text := fmt.Sprintf("%s https://%s%s", r.Method, r.Host, r.Path)
	if r.Query != "" {
		text += "?" + r.Query
	}
	if r.Headers != "" {
		text += " [" + r.Headers + "]"
	}
	if r.Body != "" {
		text += " " + r.Body
	}
	return fmt.Sprintf("%s -> %d", text, r.Status)
}

// The headers that a program sets on purpose. The others belong to its HTTP
// library.
var comparedHeaders = []string{"Authorization", "Accept", "If-None-Match", "Content-Type", "Api-Key", "X-Api-Key"}

type providers struct {
	world     *world
	testdata  string
	authority []byte // the certificate of the authority, in PEM
	server    *http.Server
	films     map[string][]int // places in the films, by the id of any provider and by the title
	shows     map[string][]int

	mu        sync.Mutex
	container string
	asked     map[string]int // how often this container made one request
	requests  []request
}

func newProviders(w *world, testdata string) *providers {
	p := &providers{world: w, testdata: testdata, asked: map[string]int{}, films: map[string][]int{}, shows: map[string][]int{}}
	for n, f := range w.Films {
		for _, key := range []string{fmt.Sprint(f.TMDb), f.IMDb, fmt.Sprint(f.TVDb), titleKey(f.Title), titleKey(plain(f.Title))} {
			if !slices.Contains(p.films[key], n) {
				p.films[key] = append(p.films[key], n)
			}
		}
	}
	for n, s := range w.Series {
		for _, key := range []string{fmt.Sprint(s.TMDb), s.IMDb, fmt.Sprint(s.TVDb), "maze" + fmt.Sprint(s.TVmaze), titleKey(s.Title), titleKey(plain(s.Title))} {
			if !slices.Contains(p.shows[key], n) {
				p.shows[key] = append(p.shows[key], n)
			}
		}
	}
	return p
}

func titleKey(title string) string {
	return "title " + strings.Join(strings.Fields(strings.ToLower(title)), " ")
}

// serve answers on address, which is a loopback address of its own.
func (p *providers) serve(address string) error {
	certificate, err := p.certify()
	if err != nil {
		return err
	}
	listener, err := tls.Listen("tcp", address, &tls.Config{Certificates: []tls.Certificate{certificate}, NextProtos: []string{"h2", "http/1.1"}})
	if err != nil {
		return err
	}
	p.server = &http.Server{Handler: http.HandlerFunc(p.handle), ErrorLog: log.New(os.Stderr, "providers: ", 0)}
	go func() { _ = p.server.Serve(listener) }()
	return nil
}

func (p *providers) certify() (tls.Certificate, error) {
	from, until := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2040, 1, 1, 0, 0, 0, 0, time.UTC)
	authorityKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	authority := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "comparison"}, NotBefore: from, NotAfter: until,
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	made, err := x509.CreateCertificate(rand.Reader, authority, authority, &authorityKey.PublicKey, authorityKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	p.authority = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: made})
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "providers"}, NotBefore: from, NotAfter: until,
		DNSNames: providerHosts, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	signed, err := x509.CreateCertificate(rand.Reader, leaf, authority, &key.PublicKey, authorityKey)
	return tls.Certificate{Certificate: [][]byte{signed}, PrivateKey: key}, err
}

// begin starts the record of one container. A container that starts again
// gets the first answers again.
func (p *providers) begin(container string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.container, p.asked = container, map[string]int{}
}

// take returns the requests so far, and starts a new record.
func (p *providers) take() []request {
	p.mu.Lock()
	defer p.mu.Unlock()
	held := p.requests
	p.requests = nil
	return held
}

// answer is what the server sends.
type answer struct {
	status  int
	headers map[string]string
	body    []byte
}

func said(body any) answer {
	data, err := json.Marshal(body)
	if err != nil {
		panic(err) // Only values of this file get here.
	}
	return answer{status: 200, body: data, headers: map[string]string{"Content-Type": "application/json"}}
}

func refused(status int, text string) answer {
	return answer{status: status, body: []byte(text), headers: map[string]string{"Content-Type": "application/json"}}
}

func (p *providers) handle(out http.ResponseWriter, in *http.Request) {
	body, _ := io.ReadAll(in.Body)
	query := in.URL.Query()
	one := request{Method: in.Method, Host: in.Host, Path: in.URL.EscapedPath(), Query: sortedQuery(query), Body: string(body)}
	var headers []string
	for _, name := range comparedHeaders {
		if value := in.Header.Get(name); value != "" {
			headers = append(headers, name+": "+value)
		}
	}
	one.Headers = strings.Join(headers, ", ")

	p.mu.Lock()
	one.Container = p.container
	times := p.asked[one.Host+one.Path+"?"+one.Query]
	p.asked[one.Host+one.Path+"?"+one.Query]++
	at := len(p.requests)
	p.requests = append(p.requests, one)
	p.mu.Unlock()

	made := p.answer(in, query, times)
	for name, value := range made.headers {
		out.Header().Set(name, value)
	}
	out.Header().Set("Content-Length", fmt.Sprint(len(made.body)))
	out.WriteHeader(made.status)
	_, _ = out.Write(made.body)

	p.mu.Lock()
	if at < len(p.requests) {
		p.requests[at].Status = made.status
	}
	p.mu.Unlock()
}

func sortedQuery(query url.Values) string {
	var parts []string
	for name, values := range query {
		for _, value := range values {
			parts = append(parts, name+"="+value)
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, "&")
}

// number is a number from 0 to below n that a text has in every run.
func number(text string, n int) int {
	sum := fnv.New64a()
	_, _ = sum.Write([]byte(text))
	return int(sum.Sum64() % uint64(n))
}

// answer chooses the provider. Some requests fail the way providers fail:
// too many requests at first, an error of the server, and an answer that is
// cut short. Which ones do is a property of the address.
func (p *providers) answer(in *http.Request, query url.Values, times int) answer {
	key := in.Host + in.URL.Path
	if in.Method == http.MethodGet && in.Host != "datasets.imdbws.com" && !strings.Contains(in.URL.Path, "configuration") {
		switch chance := number(key, 97); {
		case chance == 1 && times == 0:
			busy := refused(429, `{"status_message":"too many"}`)
			busy.headers["Retry-After"] = "1"
			return busy
		case chance == 2:
			return refused(500, "<html>an error</html>")
		case chance == 3:
			return refused(200, `{"results": [`)
		case chance == 4:
			return refused(401, `{"status_message":"Invalid API key: You must be granted a valid key.","Error":"No API key provided."}`)
		}
	}
	switch in.Host {
	case "api.themoviedb.org":
		return p.tmdb(in.URL.Path, query)
	case "www.omdbapi.com":
		return p.omdb(query)
	case "webservice.fanart.tv":
		return p.fanart(in.URL.Path)
	case "api.tvmaze.com":
		return p.tvmaze(in.URL.Path, query)
	case "peertube.example":
		return p.peertube(in.URL.Path, query)
	case "archive.org":
		return p.archive(in.URL.Path, query)
	case "api.theintrodb.org":
		return p.theintrodb(query)
	case "api.introdb.app":
		return p.introdb(query)
	case "datasets.imdbws.com":
		return p.dataset(filepath.Base(in.URL.Path), in.Header.Get("If-None-Match"))
	case "query.wikidata.org":
		return p.wikidata(query.Get("query"))
	case "hooks.example":
		return refused(204, "")
	}
	return p.pictureAt(key)
}

// pictureAt is the picture at one address, and for some addresses none.
func (p *providers) pictureAt(key string) answer {
	if strings.Contains(key, "missing") || number(key, 23) == 5 {
		return refused(404, "not found")
	}
	rng := mathrand.New(mathrand.NewPCG(uint64(number(key, 1<<30)), 7))
	kind := "image/jpeg"
	data := picture(rng, 48, 64, false)
	if number(key, 19) == 6 {
		kind, data = "text/html", []byte("<html>no picture</html>")
	}
	if number(key, 29) == 7 {
		data = nil
	}
	return answer{status: 200, body: data, headers: map[string]string{"Content-Type": kind}}
}

// The answers that providers gave to real requests.
//
//go:embed testdata/providers
var providerAnswers embed.FS

func (p *providers) recorded(name string) []byte {
	data, err := providerAnswers.ReadFile("testdata/providers/" + name)
	if err != nil {
		panic(err) // The files are in the program.
	}
	return data
}

// resolver returns the address that the hosts file gives the providers.
func resolver(address string) string {
	host, _, _ := net.SplitHostPort(address)
	var out strings.Builder
	out.WriteString("127.0.0.1 localhost\n")
	for _, name := range append(slices.Clone(providerHosts), "broker.example") {
		fmt.Fprintf(&out, "%s %s\n", host, name)
	}
	return out.String()
}
