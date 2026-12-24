// Offline release signer. The private key is read exclusively from stdin.
package main

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"hostlens/internal/release"
	"io"
	"log"
	"os"
)

func main() {
	if len(os.Args) != 5 {
		log.Fatal("usage: sign-release DIR KEY_ID VERSION COMMIT < key.pem")
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, 16384))
	if err != nil {
		log.Fatal(err)
	}
	block, _ := pem.Decode(data)
	if block == nil {
		log.Fatal("missing PKCS8 key")
	}
	raw, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	key, ok := raw.(ed25519.PrivateKey)
	if err != nil || !ok {
		log.Fatal("expected Ed25519 private key")
	}
	proof, err := release.Sign(os.Args[1], os.Args[2], os.Args[3], os.Args[4], key)
	if err != nil {
		log.Fatal(err)
	}
	if err := proof.Save(os.Args[1]); err != nil {
		log.Fatal(err)
	}
}
