package main

import (
	"fmt"
	"net/http"
	"os"
)

func main() {
	base := "http://127.0.0.1:8080"
	if len(os.Args) > 1 {
		base = os.Args[1]
	}
	response, err := http.Get(base + "/healthz")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer response.Body.Close()
	fmt.Printf("%s %s\n", response.Status, base)
	if response.StatusCode >= 500 {
		os.Exit(1)
	}
}
