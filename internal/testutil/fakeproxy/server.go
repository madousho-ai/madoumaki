package fakeproxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
)

type Request struct {
	Method string
	Host   string
	Path   string
}

// Server is a forward HTTP proxy for plain-http upstreams; it answers CONNECT with 405.
type Server struct {
	*httptest.Server

	mu       sync.Mutex
	requests []Request
	next     http.RoundTripper
}

func New(t testing.TB) *Server {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	s := &Server{next: tr}
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	if t != nil {
		t.Cleanup(func() {
			s.Close()
			tr.CloseIdleConnections()
		})
	}
	return s
}

func (s *Server) Host() string {
	u, _ := url.Parse(s.URL)
	return u.Host
}

func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

func (s *Server) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect || !r.URL.IsAbs() {
		http.Error(w, "only absolute-form http requests are proxied", http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	s.requests = append(s.requests, Request{Method: r.Method, Host: r.URL.Host, Path: r.URL.Path})
	s.mu.Unlock()

	out := r.Clone(r.Context())
	out.RequestURI = ""
	out.Header.Del("Proxy-Authorization")
	out.Header.Del("Proxy-Connection")
	resp, err := s.next.RoundTrip(out)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}
