package main

import (
	"fmt"
	"os"

	"github.com/dag12y/mediafetch/internal/app"
)

func main() {
	if err := app.Execute(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "mediafetch: %v\n", err)
		os.Exit(1)
	}
}
