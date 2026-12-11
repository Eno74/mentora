//go:build dev

package main

import (
	"log"

	"github.com/zalando/go-keyring"
)

// A dev build keeps secrets in memory, so the backend runs where there is no
// credential store (a server without a desktop session). Never ship it.
func init() {
	keyring.MockInit()
	log.Print("DEV BUILD: secrets are kept in memory and lost when the process ends")
}
