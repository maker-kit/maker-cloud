package main

import (
	"os"

	"github.com/xt-line/maker-kit/maker-cloud/services/cam/internal/fixtureworker"
)

func main() {
	os.Exit(fixtureworker.Run(os.Args[1:], os.Stderr))
}
