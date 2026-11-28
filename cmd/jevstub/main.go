// Command jevstub is a local stand-in for the judgment API.
// It is not an online model. Responses say live_model=false and provider=local-jev-stub.
package main

import (
	"log"
	"net/http"
	"os"

	"qunguan/internal/jev"
)

func main() {
	addr := env("JEV_ADDR", "127.0.0.1:18112")
	log.Printf("jev stub on %s (not a live model)", addr)
	if err := http.ListenAndServe(addr, jev.NewStub().Handler()); err != nil {
		log.Fatal(err)
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
