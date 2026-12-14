package main

import (
	"fmt"
	"net/http"
	"os"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "create-admin" {
		if len(os.Args) != 4 {
			fmt.Fprintln(os.Stderr, "Usage: psnctl create-admin <email> <online-id> (reads password from stdin)")
			os.Exit(2)
		}
		if err := createAdmin(os.Args[2], os.Args[3], os.Stdin); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("Administrator created")
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "check-xmb-tls" {
		if len(os.Args) != 4 {
			fmt.Fprintln(os.Stderr, "Usage: psnctl check-xmb-tls <https-origin> <dev_flash/data/cert>")
			os.Exit(2)
		}
		if err := checkXMBTLS(os.Args[2], os.Args[3]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("TLS 1.2 verified with firmware CA certificates: %s\n", os.Args[2])
		return
	}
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
