package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckAcceptsHTTP200(t *testing.T) {
	requestInfo := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestInfo <- r.Method + " " + r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	if err := check(server.URL + "/readyz"); err != nil {
		t.Fatalf("check returned error: %v", err)
	}
	if got, want := <-requestInfo, "GET /readyz"; got != want {
		t.Fatalf("request = %q, want %q", got, want)
	}
}

func TestCheckRejectsNon200(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	if err := check(server.URL + "/readyz"); err == nil {
		t.Fatalf("check returned nil error for HTTP 503")
	}
}

func TestCheckRejectsInvalidTargets(t *testing.T) {
	tests := []string{
		"https://localhost/readyz",
		"http://user:password@localhost/readyz",
		"http://localhost/readyz?debug=true",
		"not-a-url",
	}

	for _, target := range tests {
		t.Run(target, func(t *testing.T) {
			if err := check(target); err == nil {
				t.Fatalf("check returned nil error for invalid target")
			}
		})
	}
}
