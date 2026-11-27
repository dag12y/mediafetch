package main

import (
	"fmt"
	"os"
	"strconv"

	"github.com/dag12y/mediafetch/internal/app"
)

func main() {
	if err := app.Execute(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "mediafetch: %s\n", strconv.QuoteToASCII(err.Error()))
		os.Exit(1)
	}
}
