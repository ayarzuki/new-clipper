package main

import (
	"fmt"
	"os"
)

var Version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Printf("{\"ok\":true,\"version\":%q}\n", Version)
		return
	}
	fmt.Fprintln(os.Stderr, "usage: new-clipper version")
	os.Exit(2)
}
