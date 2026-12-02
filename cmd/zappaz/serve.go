package main

import (
	"fmt"
	"os"

	"github.com/benalexb/zappaz-go/internal/app"
	"github.com/benalexb/zappaz-go/internal/logging"
)

func runServe() int {
	if err := app.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "zappaz serve: %s\n", logging.SanitizeText(err.Error()))
		return 1
	}
	return 0
}
