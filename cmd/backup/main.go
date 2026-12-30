// Command backup validates and extracts a WebDAV backup into a new directory.
// It never loads .env, connects to a server or runs migrations.
package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"

	"filippo.io/age"
	"github.com/QuantumNous/new-api/pkg/backup"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(args []string) error {
	if (len(args) != 3 && len(args) != 4) || args[0] != "extract" {
		return errors.New("usage: backup extract <archive.tar.gz> <new-output-directory>")
	}
	src, err := os.Open(args[len(args)-2])
	if err != nil {
		return err
	}
	defer src.Close()
	var archive io.Reader = src
	// Keep the previous extract invocation for existing .tar.gz.age files only.
	if len(args) == 4 {
		key, err := os.Open(args[1])
		if err != nil {
			return err
		}
		defer key.Close()
		identities, err := age.ParseIdentities(key)
		if err != nil {
			return errors.New("invalid age identity file")
		}
		archive, err = age.Decrypt(src, identities...)
		if err != nil {
			return err
		}
	}
	manifest, err := backup.Extract(archive, args[len(args)-1])
	if err != nil {
		return err
	}
	fmt.Printf("Verified %d database(s) from New API %s (%s). No live data changed.\n", len(manifest.Databases), manifest.Version, manifest.CreatedAt)
	return nil
}
