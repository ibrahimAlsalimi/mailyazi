// Command samplemail creates a Maildir of made-up emails for trying mailyazi.
package main

import (
	"fmt"
	"os"
	"time"

	"mailyazi/internal/sample"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: samplemail NEW_DIRECTORY")
		os.Exit(2)
	}
	config, err := sample.Create(os.Args[1], time.Now())
	if err != nil {
		fmt.Fprintln(os.Stderr, "samplemail:", err)
		os.Exit(1)
	}
	fmt.Printf("Created. Try it with:\n  mailyazi -c %s\n", config)
}
