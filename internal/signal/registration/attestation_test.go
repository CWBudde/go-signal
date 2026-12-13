//go:build linux && (cgo || libsignal_go)

package registration_test

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	reg "github.com/cwbudde/go-signal/internal/signal/registration"
	"github.com/cwbudde/libsignal-go/attest/dcap"
)

func svrVector(t *testing.T, name string) []byte {
	t.Helper()
	// The pinned fork ships the same Rust vectors, including on pure-Go CI without submodules.
	file := "svr2." + name

	data, err := os.ReadFile("../../../third_party/libsignal/rust/attest/tests/data/" + file)
	if errors.Is(err, os.ErrNotExist) {
		pc := reflect.ValueOf(dcap.VerifyRemoteAttestation).Pointer()
		src, _ := runtime.FuncForPC(pc).FileLine(pc)
		data, err = os.ReadFile(filepath.Join(filepath.Dir(src), "testdata", file))
	}

	creationOK(t, err)

	return data
}

func TestRegistrationSVR2Attestation(t *testing.T) {
	t.Parallel()
	start := svrVector(t, "handshakestart")
	now := time.Unix(int64(binary.BigEndian.Uint64(svrVector(t, "timestamp"))), 0)
	policy := reg.TestPolicy{
		Measurement: hex.EncodeToString(svrVector(t, "mrenclave")),
		Advisories:  strings.Split(string(svrVector(t, "advisories")), "\n"),
		Raft:        reg.TestRaft{Group: 12510703925871071514, Min: 3, Max: 9, Version: 2, Timeout: 604800},
	}
	handshake, err := policy.Verify(start, now)
	creationOK(t, err)

	claims := handshake.Claims()
	if !bytes.Equal(claims.PublicKey, svrVector(t, "pubkey")) ||
		hex.EncodeToString(claims.Custom["config"]) != "091a51a19feff29ead1003180928023080f524" {
		t.Fatal("wrong authenticated claims")
	}

	_, err = reg.VerifySVR2(start, now)
	if !errors.Is(err, reg.ErrAttestation) {
		t.Fatal("staging accepted in production")
	}

	for _, change := range []func(*reg.TestPolicy){
		func(p *reg.TestPolicy) { p.Raft.Group = 0 },
		func(p *reg.TestPolicy) { p.Raft.Min++ },
		func(p *reg.TestPolicy) { p.Raft.Max++ },
		func(p *reg.TestPolicy) { p.Raft.Majority++ },
		func(p *reg.TestPolicy) { p.Raft.Version++ },
		func(p *reg.TestPolicy) { p.Raft.Timeout++ },
		func(p *reg.TestPolicy) { p.Raft.Simulated = true },
		func(p *reg.TestPolicy) { p.Measurement = strings.Repeat("00", 32) },
		func(p *reg.TestPolicy) { p.Advisories = nil },
	} {
		bad := policy
		change(&bad)

		_, err = bad.Verify(start, now)
		if !errors.Is(err, reg.ErrAttestation) {
			t.Fatal("policy mismatch accepted")
		}
	}

	_, err = policy.Verify(start, now.AddDate(1, 0, 0))
	if !errors.Is(err, reg.ErrAttestation) {
		t.Fatal("expired evidence")
	}

	for _, offset := range []int{100, len(start) / 2} {
		bad := bytes.Clone(start)
		bad[offset] ^= 1

		_, err = policy.Verify(bad, now)
		if !errors.Is(err, reg.ErrAttestation) {
			t.Fatal("tampered quote or endorsements")
		}
	}

	raw := maps.Clone(claims.Custom)
	raw["pk"] = claims.PublicKey
	checkClaims(t, policy, raw)
}

func checkClaims(t *testing.T, policy reg.TestPolicy, raw map[string][]byte) {
	t.Helper()

	limits := bytes.Clone(raw["minimum_limits"])

	limits[len(limits)-1] = 20
	for key, invalid := range map[string][][]byte{
		"pk":             {nil, {1}, make([]byte, 32)},
		"config":         {nil, {1}, append(bytes.Clone(raw["config"]), 0x38, 1)},
		"minimum_limits": {nil, {1}, limits, limits[:len(limits)-1], append(bytes.Clone(limits), limits...)},
	} {
		for _, value := range invalid {
			bad := maps.Clone(raw)

			bad[key] = value
			if policy.ValidClaims(bad) {
				t.Fatal("accepted invalid", key)
			}
		}
	}
}
