package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConsolePagesFreshHTMLAndUnchangedAssets(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "index.html"), []byte("current console build"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "index-hash.js"), []byte("console asset"), 0600); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerConsolePages(mux, directory)
	for _, target := range []string{"/console/", "/console/?v=new-build", "/console/index.html"} {
		t.Run(target, func(t *testing.T) {
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, target, nil))
			if !strings.Contains(response.Header().Get("Cache-Control"), "no-store") {
				t.Fatalf("HTML can be cached: %v", response.Header())
			}
			if target != "/console/index.html" && (response.Code != http.StatusOK || response.Body.String() != "current console build") {
				t.Fatalf("wrong entry document: %d %s", response.Code, response.Body.String())
			}
		})
	}
	asset := httptest.NewRecorder()
	mux.ServeHTTP(asset, httptest.NewRequest(http.MethodGet, "/console/index-hash.js", nil))
	if asset.Code != http.StatusOK || asset.Body.String() != "console asset" || asset.Header().Get("Cache-Control") != "" {
		t.Fatalf("asset behavior changed: %d %v %s", asset.Code, asset.Header(), asset.Body.String())
	}
	redirect := httptest.NewRecorder()
	mux.ServeHTTP(redirect, httptest.NewRequest(http.MethodGet, "/console?v=new-build", nil))
	if redirect.Code != http.StatusPermanentRedirect || redirect.Header().Get("Location") != "/console/?v=new-build" {
		t.Fatalf("versioned navigation lost on redirect: %d %v", redirect.Code, redirect.Header())
	}
}
