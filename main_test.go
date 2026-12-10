package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckHealth(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
		}))
		err := checkHealth(s.URL)
		s.Close()
		if (err == nil) != (status == http.StatusOK) {
			t.Fatalf("HTTP %d returned %v", status, err)
		}
	}
}
