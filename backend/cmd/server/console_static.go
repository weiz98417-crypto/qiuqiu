package main

import (
	"net/http"
	"path"
)

// HTML always points at the current hash-named Vite assets. Caching the entry
// document can otherwise keep the console on an old build after an update.
func registerConsolePages(mux *http.ServeMux, directory string) {
	files := http.StripPrefix("/console/", http.FileServer(http.Dir(directory)))
	mux.HandleFunc("/console", func(w http.ResponseWriter, r *http.Request) {
		location := "/console/"
		if r.URL.RawQuery != "" {
			location += "?" + r.URL.RawQuery
		}
		noCache(w)
		http.Redirect(w, r, location, http.StatusPermanentRedirect)
	})
	mux.HandleFunc("/console/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/console/" || path.Ext(r.URL.Path) == ".html" {
			noCache(w)
		}
		files.ServeHTTP(w, r)
	})
}
