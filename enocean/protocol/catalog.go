// Package protocol shares the original EnOcean catalog with the Go EEP decoder.
package protocol

import _ "embed"

//go:embed EEP.xml
var catalog string

// Catalog returns the embedded XML used by both implementations.
func Catalog() string { return catalog }
