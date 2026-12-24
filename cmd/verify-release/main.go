// Bootstrap verifier distributed through an independent trusted channel.
package main

import (
	"hostlens/internal/release"
	"log"
	"os"
	"strings"
)

func main() {
	if len(os.Args) != 4 {
		log.Fatal("usage: verify-release DIR VERSION CURRENT_VERSION")
	}
	if err := release.CheckDirectory(os.Args[1], strings.TrimPrefix(os.Args[2], "v"), os.Args[3]); err != nil {
		log.Fatal(err)
	}
}
