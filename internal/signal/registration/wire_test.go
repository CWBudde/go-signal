//go:build linux && (cgo || libsignal_go)

package registration //nolint:testpackage // Expose the local peer only in test builds.

import "crypto/tls"

func NewTestTransport(origin string, config *tls.Config) Transport {
	return chatTransport{origin: origin, tlsConfig: config}
}

func DecodeReply(req Request, frame []byte) (Response, error) { return req.decode(frame) }
