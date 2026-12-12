//go:build linux && (cgo || libsignal_go)

package registration

import (
	"bytes"
	"crypto/ecdh"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/cwbudde/libsignal-go/attest/dcap"
	"github.com/cwbudde/libsignal-go/attest/enclave"
	"google.golang.org/protobuf/encoding/protowire"
)

// 2026Q3_PROD only. libsignal 8fc2113 rust/{net/src/env,attest/src/constants}.rs,
// confirmed against upstream ed4fb2a9f2d5b531db2bc16ecf047533aad185f1.
// signal-cli 2a9a4b1 LiveConfig also agrees on origin and current measurement.
// Upgrade the endpoint, attestation policy and PIN salt group together.
const (
	svrMeasurement = "fdbbacdc0c043d0d53fe1440f62728de0386f45ab0a275bd8f99e03a02af355e"
	svrURL         = "wss://svr2.signal.org/v1/" + svrMeasurement
	svrGroup       = 9849236121871729655
	maxSVRFrame    = 1 << 20
)

var ErrAttestation = errors.New("SVR2 attestation failed")

type raftConfig struct {
	Group, Min, Max, Majority, Version, Timeout uint64
	Simulated                                   bool
}

type svrPolicy struct {
	Measurement string
	Advisories  []string
	Raft        raftConfig
}

func VerifySVR2(start []byte, now time.Time) (*enclave.Handshake, error) {
	const minVoting, maxVoting, majority, version, timeout = 4, 13, 2, 2, 604800

	policy := svrPolicy{
		Measurement: svrMeasurement,
		Advisories:  []string{"INTEL-SA-00615", "INTEL-SA-00657"},
		Raft: raftConfig{
			Group: svrGroup, Min: minVoting, Max: maxVoting, Majority: majority,
			Version: version, Timeout: timeout,
		},
	}

	return policy.Verify(start, now)
}

func (policy svrPolicy) Verify(start []byte, now time.Time) (*enclave.Handshake, error) {
	measurement, err := hex.DecodeString(policy.Measurement)
	if err != nil || len(measurement) != 32 || len(start) > maxSVRFrame {
		return nil, ErrAttestation
	}
	// Never use the reserved test-only key in field 1. Keep the same private
	// snapshot for both the additional Raft checks and the Noise handshake.
	fields, ok := svrFields(bytes.Clone(start), protowire.BytesType, protowire.BytesType, protowire.BytesType)
	if !ok || len(fields[2].data) == 0 || len(fields[3].data) == 0 {
		return nil, ErrAttestation
	}

	evidence, endorsements := fields[2].data, fields[3].data

	claims, err := dcap.VerifyRemoteAttestation(evidence, endorsements, [32]byte(measurement),
		policy.Advisories, now.Add(enclave.SkewAdjustment))
	if err != nil || !policy.ValidClaims(claims) {
		return nil, ErrAttestation
	}

	handshake, err := enclave.NewSGXHandshake(measurement, evidence, endorsements,
		policy.Advisories, now, enclave.PostQuantum)
	if err != nil {
		return nil, ErrAttestation
	}

	return handshake, nil
}

func (policy svrPolicy) ValidClaims(raw map[string][]byte) bool {
	claims, err := enclave.ClaimsFromCustom(raw)
	if err != nil || !validHandshakeKey(claims.PublicKey) || !validMinimums(claims.Custom["minimum_limits"]) {
		return false
	}

	const scalar = protowire.VarintType

	fields, ok := svrFields(claims.Custom["config"], protowire.Fixed64Type, scalar, scalar, scalar, scalar, scalar, scalar)
	if !ok || fields[7].value > 1 {
		return false
	}

	return policy.Raft == (raftConfig{
		Group: fields[1].value, Min: fields[2].value, Max: fields[3].value,
		Majority: fields[4].value, Version: fields[5].value, Timeout: fields[6].value, Simulated: fields[7].value == 1,
	})
}

func validHandshakeKey(data []byte) bool {
	key, err := ecdh.X25519().NewPublicKey(data)
	if err != nil {
		return false
	}
	// A fixed probe detects low-order points. Its output never becomes a session key.
	const keyLength = 32

	probe, err := ecdh.X25519().NewPrivateKey(make([]byte, keyLength))
	if err != nil {
		return false
	}

	_, err = probe.ECDH(key)

	return err == nil
}

func validMinimums(data []byte) bool {
	seen := make(map[string]bool)

	const (
		entryTag = 0x0a
		required = "sgx_tcb_evaluation_data_number"
	)

	for len(data) > 0 {
		if data[0] != entryTag {
			return false
		}

		entry, n := protowire.ConsumeBytes(data[1:])
		if n < 0 {
			return false
		}

		pair, ok := svrFields(entry, protowire.BytesType, protowire.BytesType)
		if !ok {
			return false
		}

		key, value := string(pair[1].data), pair[2].data
		if !validMinimumEntry(key, value) || seen[key] {
			return false
		}

		if key == required && !validTCB(value) {
			return false
		}

		seen[key] = true
		data = data[1+n:]
	}

	return seen[required]
}

func validMinimumEntry(key string, value []byte) bool {
	return utf8.ValidString(key) && key != "" && len(value) != 0
}

func validTCB(value []byte) bool {
	const (
		minTCB     = 21
		uint64Size = 8
	)

	return len(value) == uint64Size && binary.BigEndian.Uint64(value) >= minTCB
}

type svrField struct {
	data    []byte
	value   uint64
	present bool
}

// Decode the small non-repeated protobuf messages in attest/src/proto/svr.proto
// and net/src/proto/svr2.proto. Index by field number. Reject duplicate fields,
// unknown alternatives and wire type mismatches instead of applying last-wins.
func svrFields(data []byte, types ...protowire.Type) ([]svrField, bool) {
	fields := make([]svrField, len(types)+1)
	for len(data) > 0 {
		num, kind, n := protowire.ConsumeTag(data)
		if n < 0 || num < 1 || int(num) > len(types) || types[num-1] != kind || fields[num].present {
			return nil, false
		}

		data = data[n:]
		fields[num].present = true

		n = fields[num].consume(kind, data)
		if n < 0 {
			return nil, false
		}

		data = data[n:]
	}

	return fields, true
}

func (field *svrField) consume(kind protowire.Type, data []byte) int {
	var n int

	switch kind {
	case protowire.BytesType:
		field.data, n = protowire.ConsumeBytes(data)
	case protowire.VarintType:
		field.value, n = protowire.ConsumeVarint(data)
	case protowire.Fixed64Type:
		field.value, n = protowire.ConsumeFixed64(data)
	case protowire.StartGroupType, protowire.EndGroupType, protowire.Fixed32Type:
		return -1
	default:
		return -1
	}

	return n
}
