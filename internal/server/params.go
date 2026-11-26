package server

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

func rPathID(r *http.Request) string {
	return chi.URLParam(r, "id")
}
