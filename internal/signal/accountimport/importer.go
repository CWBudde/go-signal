//go:build cgo || libsignal_go

package accountimport

// Importer converts a stopped account without constructing a live client.
// Its zero value is ready to use.
type Importer struct{ step func(string) }
